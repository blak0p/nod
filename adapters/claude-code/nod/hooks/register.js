// nod — Claude Code mod (plugin) for the nod secrets broker.
//
// Registers exactly two tools of the one `nod` plugin (S1): `nod_sudo`
// (mcp__nod__nod_sudo) runs a command as root, and `nod_secrets`
// (mcp__nod__nod_secrets) runs a command with named secret environment
// variables. Each call always requests the sudo password or at least one named
// value, so the core always opens its native Run/Deny window — that window is
// the ONLY approval (S4). The mod registers no `tool.check` hook and never
// shows a chat prompt; nothing is approved in the chat.
//
// Secret values and the sudo password NEVER enter Claude Code: the protocol v2
// request carries `reason`, `command`, `cwd`, secret NAMES and the `sudo` flag
// only; the core collects the values itself in its own window (the only
// approval, S9) and returns only redacted output. Everything the mod returns is persisted in
// ~/.claude/projects/*.jsonl and model-visible (L5b), so the result holds
// only ok / exit_code / output (/ truncated / error) — never the request.
//
// Process API: $.process.run with one-shot stdin, verified on 2.1.318 (L5c);
// $.process.open (2.1.336+) is not needed. $.process.run defaults to a 30 s
// timeout and caps at 10 min (S5): the approval windows wait INSIDE the core
// process, so the run timeout must cover the approval window plus the command,
// never the 30 s default, and a timeout yields a clear ok:false result. The
// core's approval window waits on its own fixed limit (5 min, promptTimeout in
// core/runner/runner.go) and the request's timeout_seconds bounds ONLY the
// command, starting after Run — so one core call can last window + command.
// The adapter's run timeout is core command timeout + approval limit + a grace
// margin (capped at 10 min), and the core timeout it sends is capped at 295 s,
// so the core times out cleanly and reports instead of being killed — killing
// `nod exec` would orphan the command's process group.
//
// Input hardening (T6, advisory R1-001): commands containing terminal control
// characters or invisible/bidi Unicode are rejected before anything is
// spawned; commands containing the end-of-command marker text are refused, so
// a renderer that appends that marker over the command cannot be forged from
// inside the command. Long runs of blank lines (which would push the real end
// out of view) are rejected too — the decision is reject, not collapse, so the
// reviewed bytes and the run bytes stay identical.
//
// T7 tuning (advisories R3-padding-false-positive, R3-legit-format-chars,
// R1-001 / R1-inline-padding): the padding rule no longer counts lines of
// closing brackets or block keywords (`}`, `)`, `};`, `fi`, `done`), so
// heredocs and nested structures pass; ZWJ/ZWNJ/VS16 are allowed when they
// are part of visible text (emoji sequences, letter-to-letter); inline
// whitespace runs inside a line with content, tab-only lines and Unicode
// hyphen lookalike end markers (compared after NFKC + lookalike
// normalization) are refused.

// S1: two tools of the one `nod` plugin. Full tool event:
// mcp__<plugin name>__<registered name>.
export const SUDO_TOOL_NAME = "nod_sudo";
export const SUDO_TOOL_EVENT = "mcp__nod__nod_sudo";
export const SECRETS_TOOL_NAME = "nod_secrets";
export const SECRETS_TOOL_EVENT = "mcp__nod__nod_secrets";

// Tool descriptions (S1/S4): nod's native window is the only approval; the
// chat shows no prompt and the model sees only the redacted result.
export const SUDO_TOOL_DESCRIPTION =
  "Run a shell command as root. Always pass `reason`: one line saying why you run it " +
  "(shown to the user above the command). nod's native window shows the exact command and " +
  "asks Run/Deny; the sudo password is typed there and never enters the chat. " +
  "The command runs elevated even when it does not start with `sudo`; the agent " +
  "only sees the output. Commands run in sh on Linux/macOS and in PowerShell on Windows.";
export const SECRETS_TOOL_DESCRIPTION =
  "Run a shell command with secret environment variables injected. Always pass `reason`: " +
  "one line saying why you run it (shown to the user above the command). Send only the " +
  "secret NAMES; nod's native window asks Run/Deny and collects the values in a " +
  "masked field, so they never enter the chat. The agent only sees the output " +
  "with every secret redacted. Secrets reach the command as environment variables named exactly as requested: reference them as `$NAME` (sh, Linux/macOS) or `$env:NAME` (PowerShell, Windows). Commands run in sh on Linux/macOS and in PowerShell on Windows.";

export const PROTOCOL_VERSION = 2;
export const ADAPTER_NAME = "claude-code";
export const MAX_REASON_CHARS = 200;

/**
 * This plugin's own version. A constant, not a read of plugin.json: the mod
 * host may not provide Node builtins, and a static import of one would stop
 * the whole plugin from loading. A test keeps it equal to plugin.json.
 */
export const ADAPTER_VERSION = "0.2.0";

/** Absolute POSIX (/x) or Windows (C:\x, C:/x, \\server\share) path. */
function isAbsolute(p) {
  return p.startsWith("/") || /^[A-Za-z]:[\\/]/.test(p) || p.startsWith("\\\\");
}

// $.process.run: default 30 s, max 10 min (S5). The core enforces
// timeout_seconds itself for the command; the approval window runs on its own
// fixed limit outside it. The adapter clamps to what $.process.run allows.
export const DEFAULT_TIMEOUT_SECONDS = 600;
export const MAX_RUN_TIMEOUT_MS = 600_000;
// Grace margin: the adapter's $.process.run timeout is always the core timeout
// plus this margin (capped at MAX_RUN_TIMEOUT_MS), so the core reaches its own
// deadline first and reports the timeout cleanly. Killing `nod exec` mid-run
// would orphan the command's process group.
export const RUN_TIMEOUT_GRACE_MS = 5_000;
// The core's approval window waits on its own fixed limit before the request's
// timeout_seconds starts counting (promptTimeout in core/runner/runner.go:
// 5 * time.Minute). Mirrored here so the run timeout covers window + command.
export const CORE_APPROVAL_TIMEOUT_MS = 300_000;
// The core command timeout is capped so window + command + grace fit the
// 10-min max: (600000 - 300000 - 5000) / 1000 = 295 s.
export const CORE_MAX_TIMEOUT_SECONDS =
  (MAX_RUN_TIMEOUT_MS - CORE_APPROVAL_TIMEOUT_MS - RUN_TIMEOUT_GRACE_MS) / 1000; // 295
const VERSION_CHECK_TIMEOUT_MS = 10_000;

export const CORE_NOT_FOUND_MESSAGE =
  "nod core not found: install it with `cd core && go build -o ~/.local/bin/nod ./cmd/nod` or set NOD_BIN.";
// Gating fail-closed fallback (claude plugin validate: "gating hook without
// .catch"): if an internal step ever throws, tool.call returns this deny —
// nothing is spawned and nothing is asked. There is no tool.check hook (S4).
const GATING_CALL_FALLBACK_ERROR =
  "nod failed closed: an internal error occurred; the command was not run";

const SECRET_NAME_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

// T6 R1-001 + T7 (fail-closed input rules, decided and documented):
//  - Terminal control characters: C0 except \n and \t (so ESC, CR, backspace,
//    NUL, ...), DEL (U+007F) and C1 (U+0080–U+009F) are refused — they can
//    make the approved rendering differ from what runs.
//  - Invisible/bidi/format Unicode is refused by Unicode general category
//    (\p{Cf} format — covers U+00AD, U+061C, U+180E, U+200B–U+200F,
//    U+202A–U+202E, U+2060–U+2064, U+2066–U+2069, U+206A–U+206F, U+FFF9–
//    U+FFFB, U+E0001, U+E0020–U+E007F, U+FEFF — plus \p{Cs} lone surrogates,
//    \p{Co} private use, \p{Cn} unassigned and \p{Zl}/\p{Zp} U+2028/U+2029),
//    plus explicit ranges for invisible fillers that are not Cf (U+034F,
//    U+115F–U+1160, U+17B4–U+17B5, U+2800, U+3164, U+FFA0) and variation
//    selectors (U+FE00–U+FE0F, U+E0100–U+E01EF). \n and \t stay allowed;
//    visible spaces (U+00A0, U+2003, U+202F, U+3000) stay allowed. Note:
//    \p{Cn} (unassigned) classification depends on the Node/ICU Unicode
//    version — a code point unassigned today can become assigned later.
//  - T7 (R3-legit-format-chars): ZWJ (U+200D), ZWNJ (U+200C) and VS16
//    (U+FE0F) are allowed ONLY inside visible text — ZWJ between two
//    Extended_Pictographic characters (the previous side may carry a VS16,
//    e.g. ❤️‍🔥), VS16 directly after an Extended_Pictographic base. ZWNJ is
//    narrower still (T7-verify F1): only between two letters of scripts
//    that actually use ZWNJ (Arabic/Persian/Urdu and the Indic scripts) —
//    ZWNJ between Latin/ASCII letters is refused, because it changes the
//    word (an $HO<ZWNJ>ME variable is not $HOME). Isolated, leading, repeated, or
//    whitespace/punctuation-adjacent occurrences stay refused (they can hide
//    or reflow content). Keycap bases (digits, `#`, `*`) are deliberately
//    NOT accepted as VS16/ZWJ neighbours — fail closed.
//  - Padding runs (T7-verify F2 restores the L11 invariant): ANY line with
//    no alphanumeric character (letter or digit) counts toward a run of
//    consecutive no-alphanumeric lines, and a run longer than 3 is refused —
//    EXCEPT that pure closer lines (optional leading whitespace, then only
//    `)` `]` `}` with an optional trailing `;` or `,`, and no trailing
//    whitespace beyond normal) may extend the run up to a hard cap of 8
//    consecutive no-alphanumeric lines (T7 R3-padding-false-positive: heredoc
//    and nested-JSON closer stacks pass; `fi`/`done` contain alphanumerics
//    and reset the run anyway). Blank/filler lines inside an extended run
//    never reset it and never extend it — only closers do. Exactly one
//    trailing empty line (the final "" after a terminating newline) is
//    ignored when counting runs (T7-verify2 A1); two trailing empty lines
//    still count. Additionally refused: a line with MORE THAN 200 TOTAL
//    whitespace characters only when whitespace also dominates the line
//    (> 50% of its characters, T7-verify2 A3 — a `git add` line with 250
//    file names is ~250 spaces of ~1800 chars and stays allowed), and a run
//    of more than 40 whitespace characters inside a line WITH visible
//    content (T7 R1-inline-padding — it pushes text off-screen) — not
//    collapsed, because collapsing would make the approved bytes differ from
//    the run bytes.
//  - The end-of-command marker text may not appear inside a command (any
//    "(--- end of command," prefix is refused). T7 (R1-001): the comparison
//    runs after NFKC normalization and replacing Unicode hyphen/dash
//    lookalikes (U+2010–U+2015, U+2212; U+FE58/U+FE63/U+FF0D also fold to
//    `-` under NFKC), so a lookalike marker is refused too. Lookalikes
//    themselves are legitimate punctuation elsewhere and stay allowed.
// Errors name the character class and the code point, never the command.
const MAX_CONSECUTIVE_PADDING_LINES = 3;
// T7-verify F2: pure closers may extend a no-alphanumeric run beyond 3, but
// never past this hard cap of consecutive no-alphanumeric lines.
const MAX_PADDING_RUN_WITH_CLOSERS = 8;
const MAX_WHITESPACE_LINE_CHARS = 200;
// T7 (R1-inline-padding): consecutive-whitespace runs inside a line with
// visible content (a whitespace-only line is exempt here: it counts toward
// the padding run and the per-line total-whitespace rule covers it).
const MAX_INLINE_WHITESPACE_RUN = 40;
const INLINE_WHITESPACE_RUN_RE = new RegExp(`\\s{${MAX_INLINE_WHITESPACE_RUN + 1},}`);
// L11 invariant (restored by T7-verify F2): a line counts toward the padding
// run when it holds no letter and no digit.
const ALNUM_RE = /[\p{L}\p{N}]/u;
// T7-verify F2: a PURE closer line — optional leading whitespace, then only
// `)` `]` `}` (one or more), an optional trailing `;` or `,`, and no trailing
// whitespace beyond normal spaces/tabs. Such lines may extend a
// no-alphanumeric run up to MAX_PADDING_RUN_WITH_CLOSERS.
const CLOSER_LINE_RE = /^[ \t]*[)\]}]+[;,]?[ \t]*$/;
// T7 (R3-legit-format-chars): the three format characters allowed inside
// visible text under strict context rules (see the rule block above).
const ZWNJ_CP = 0x200c;
const ZWJ_CP = 0x200d;
const VS16_CP = 0xfe0f;
// T7-verify F1: the scripts that actually use ZWNJ in visible text — Arabic
// script (incl. Persian/Urdu presentation forms) and the main Indic scripts.
// ZWNJ between Latin/ASCII letters is refused: it changes the word.
const ZWNJ_SCRIPT_RE =
  /[\u0600-\u06FF\u0750-\u077F\u08A0-\u08FF\uFB50-\uFDFF\uFE70-\uFEFF\u0900-\u097F\u0980-\u09FF\u0A00-\u0A7F\u0A80-\u0AFF\u0B00-\u0B7F\u0B80-\u0BFF\u0C00-\u0C7F\u0C80-\u0CFF\u0D00-\u0D7F\u0D80-\u0DFF]/u;
// Emoji context for ZWJ/VS16 (T7-verify advisory): the real Unicode
// Extended_Pictographic property — not a hand-rolled range, so circled
// letters, arrows and keycap bases do not count as emoji. (©/® are part of
// Extended_Pictographic by definition; like \p{Cn}, this classification
// depends on the Node/ICU Unicode version.)
const EMOJI_CP_RE = /\p{Extended_Pictographic}/u;

// Per-code-point Unicode-property refusals, in check order.
const UNSAFE_CLASS_TESTS = [
  [/\p{Cs}/u, "a lone surrogate"],
  [/\p{Cf}/u, "an invisible/format character (Unicode Cf)"],
  [/\p{Co}/u, "a private-use character"],
  [/\p{Cn}/u, "an unassigned character"],
  [/[\p{Zl}\p{Zp}]/u, "a Unicode line/paragraph separator"],
];
// Invisible fillers and variation selectors that are not Cf but render as
// nothing (or as a space): Hangul/braille/Khmer fillers and VS1–VS256.
const INVISIBLE_FILLER_RE =
  /[\u034F\u115F\u1160\u17B4\u17B5\u2800\u3164\uFFA0\uFE00-\uFE0F]|[\u{E0100}-\u{E01EF}]/u;
function controlCharClass(cp) {
  if (cp === 0x001b) return "ESC";
  if (cp === 0x000d) return "carriage return (CR)";
  if (cp === 0x0008) return "backspace";
  if (cp === 0x0000) return "NUL";
  if (cp === 0x007f) return "DELETE (DEL)";
  if (cp <= 0x1f) return "a C0 control character";
  return "a C1 control character";
}

function hex4(cp) {
  return cp.toString(16).toUpperCase().padStart(4, "0");
}

function isEmojiCp(cp) {
  return EMOJI_CP_RE.test(String.fromCodePoint(cp));
}

function isLetterCp(cp) {
  return /\p{L}/u.test(String.fromCodePoint(cp));
}

/**
 * T7: the code point before index i is an emoji base, possibly rendered with
 * an emoji-presentation selector (❤️‍🔥: U+2764 U+FE0F U+200D ...), so a ZWJ
 * after VS16 still counts as an emoji-to-emoji context. A raw VS16 or ZWJ
 * neighbour never does (repeats stay refused).
 */
function prevIsEmojiOrEmojiPresentation(cps, i) {
  if (i <= 0) return false;
  const prev = cps[i - 1];
  if (isEmojiCp(prev)) return true;
  return prev === VS16_CP && i >= 2 && isEmojiCp(cps[i - 2]);
}

/**
 * Reject a command that could render differently in the approval window than
 * it runs, or that carries invisible/bidi/format Unicode. Returns an error
 * message naming the character class and code point (exactly once), or null
 * when the command is clean. The message NEVER contains the command text.
 */
export function findUnsafeCommandChar(command) {
  const cps = [...command].map((ch) => ch.codePointAt(0));
  for (let i = 0; i < cps.length; i++) {
    const cp = cps[i];
    const prev = i > 0 ? cps[i - 1] : null;
    const next = i < cps.length - 1 ? cps[i + 1] : null;
    if (cp === 0x000a || cp === 0x0009) continue; // \n and \t stay allowed
    // T7 (R3-legit-format-chars): ZWJ/ZWNJ/VS16 are allowed only inside
    // visible text; every other occurrence stays refused (fail closed).
    if (cp === ZWJ_CP) {
      if (next !== null && isEmojiCp(next) && prevIsEmojiOrEmojiPresentation(cps, i)) continue;
      return `invalid input: command contains ZWJ (U+${hex4(cp)}) outside an emoji-to-emoji context; invisible and bidi characters are not allowed`;
    }
    if (cp === ZWNJ_CP) {
      // T7-verify F1: only letters of scripts that use ZWNJ (Arabic/Persian,
      // Indic) — a ZWNJ between Latin/ASCII letters changes the word and is
      // refused even though both neighbours are letters.
      if (
        prev !== null &&
        next !== null &&
        isLetterCp(prev) &&
        isLetterCp(next) &&
        ZWNJ_SCRIPT_RE.test(String.fromCodePoint(prev)) &&
        ZWNJ_SCRIPT_RE.test(String.fromCodePoint(next))
      ) {
        continue;
      }
      return `invalid input: command contains ZWNJ (U+${hex4(cp)}) outside a letter-to-letter context in scripts that use ZWNJ; invisible and bidi characters are not allowed`;
    }
    if (cp === VS16_CP) {
      if (prev !== null && isEmojiCp(prev)) continue;
      return `invalid input: command contains VS16 (U+${hex4(cp)}) without a preceding emoji base; invisible and bidi characters are not allowed`;
    }
    if (cp <= 0x1f || cp === 0x007f || (cp >= 0x0080 && cp <= 0x009f)) {
      return `invalid input: command contains ${controlCharClass(cp)} (U+${hex4(cp)}); terminal control characters are not allowed`;
    }
    if (cp >= 0xd800 && cp <= 0xdfff) {
      return `invalid input: command contains a lone surrogate (U+${hex4(cp)}); invisible and bidi characters are not allowed`;
    }
    if (INVISIBLE_FILLER_RE.test(String.fromCodePoint(cp))) {
      return `invalid input: command contains an invisible filler or variation selector (U+${hex4(cp)}); invisible and bidi characters are not allowed`;
    }
    for (const [re, label] of UNSAFE_CLASS_TESTS) {
      if (re.test(String.fromCodePoint(cp))) {
        return `invalid input: command contains ${label} (U+${hex4(cp)}); invisible and bidi characters are not allowed`;
      }
    }
  }
  return null;
}

// T7 (R1-001): Unicode hyphen/dash lookalikes that could imitate the end
// marker. NFKC already folds U+FE58/U+FE63/U+FF0D to `-`; the rest are
// replaced explicitly before the marker comparison.
const HYPHEN_LOOKALIKE_RE = /[\u2010-\u2015\u2212]/g;

/**
 * Refuse commands whose layout could push the real end of the command out of
 * view (runs of blank/comment-only/separator-only lines, inline whitespace
 * runs, one huge whitespace line) or forge the approval end marker — the
 * marker check compares after NFKC + hyphen-lookalike normalization, so a
 * lookalike marker is refused too (T7).
 */
export function findUnsafeCommandLayout(command) {
  const normalized = command.normalize("NFKC").replace(HYPHEN_LOOKALIKE_RE, "-");
  if (normalized.includes(END_MARKER_PREFIX)) {
    return "invalid input: command contains the approval end-of-command marker text; it is not allowed";
  }
  const lines = command.split("\n");
  // T7-verify2 A1: a command ending with a terminating newline carries one
  // trailing empty line that is not content — ignore exactly it when
  // counting runs, so a closer stack followed by a final newline is not
  // padding. Two trailing empty lines still count (only one is dropped).
  if (lines[lines.length - 1] === "") lines.pop();
  let run = 0;
  for (const line of lines) {
    const trimmed = line.trim();
    // T7 (R1-inline-padding): a whitespace run inside a line WITH visible
    // content pushes text off-screen within the line. Whitespace-only lines
    // are exempt here (they count toward the padding run below).
    if (trimmed !== "" && INLINE_WHITESPACE_RUN_RE.test(line)) {
      return `invalid input: command contains a run of more than ${MAX_INLINE_WHITESPACE_RUN} whitespace characters inside a line with visible content; inline whitespace padding is not allowed`;
    }
    // T7-verify F2 + A3: the TOTAL whitespace of a line is capped, not just
    // consecutive runs — but only when the whitespace also DOMINATES the
    // line (> 50% of its characters). A line of 40-space + `;` groups never
    // trips the inline rule but carries thousands of whitespace chars and is
    // whitespace-dominated; a `git add` line with 250 file names has ~250
    // spaces among ~1800 non-whitespace chars and stays allowed.
    const whitespaceCount = (line.match(/\s/g) || []).length;
    if (whitespaceCount > MAX_WHITESPACE_LINE_CHARS && whitespaceCount * 2 > line.length) {
      return `invalid input: command contains a single line of more than ${MAX_WHITESPACE_LINE_CHARS} whitespace characters; whitespace padding is not allowed`;
    }
    // T7-verify F2 (L11 invariant restored): ANY line with no alphanumeric
    // character counts toward a run of consecutive no-alphanumeric lines.
    // A run longer than 3 is refused, EXCEPT that pure closer lines (`)`,
    // `]`, `}`, optional leading/trailing spaces/tabs and trailing `;`/`,`,
    // e.g. `\t}`, `});`, `})  `) may extend it up to the hard cap — so
    // heredoc/nested-JSON closer stacks pass while unbounded bracket or
    // punctuation padding does not. Blank/filler lines inside an extended
    // run neither reset nor extend it. `fi`/`done` hold alphanumerics and
    // reset the run anyway.
    if (!ALNUM_RE.test(line)) {
      run += 1;
      if (run > MAX_PADDING_RUN_WITH_CLOSERS) {
        return `invalid input: command contains a run of more than ${MAX_PADDING_RUN_WITH_CLOSERS} consecutive lines; padding is not allowed`;
      }
      if (run > MAX_CONSECUTIVE_PADDING_LINES && !CLOSER_LINE_RE.test(line)) {
        return `invalid input: command contains a run of more than ${MAX_CONSECUTIVE_PADDING_LINES} blank or comment-only lines; blank-line padding is not allowed`;
      }
    } else {
      run = 0;
    }
  }
  return null;
}

// Any marker-shaped text is refused, not just the exact marker of the current
// command: a command carrying a fake-count marker could make a truncating
// renderer end the command there.
export const END_MARKER_PREFIX = "(--- end of command,";

export const SUDO_INPUT_SCHEMA = {
  type: "object",
  properties: {
    reason: {
      type: "string",
      description: `Why you run this command, in one line of at most ${MAX_REASON_CHARS} characters, no line breaks. The user reads it above the command in nod's window.`,
    },
    command: {
      type: "string",
      description: "The shell command to run as root (sh on Linux/macOS, PowerShell on Windows).",
    },
    timeout_seconds: {
      type: "number",
      description: `Run timeout in seconds (minimum 1), covering the command only — the native approval prompt waits on its own fixed limit of up to 5 minutes before this starts (default ${CORE_MAX_TIMEOUT_SECONDS}; effective cap ${CORE_MAX_TIMEOUT_SECONDS} so the core reports its own timeout before the adapter stops the run).`,
    },
  },
  required: ["reason", "command"],
};

export const SECRETS_INPUT_SCHEMA = {
  type: "object",
  properties: {
    reason: {
      type: "string",
      description: `Why you run this command, in one line of at most ${MAX_REASON_CHARS} characters, no line breaks. The user reads it above the command in nod's window.`,
    },
    command: {
      type: "string",
      description:
        "The shell command to run, in sh on Linux/macOS or PowerShell on Windows; reference secrets as $NAME (sh) or $env:NAME (PowerShell). Values never appear in the command text.",
    },
    secrets: {
      type: "array",
      items: { type: "string" },
      minItems: 1,
      description:
        "Env-var NAMES whose values must be injected, exactly as the command references them (at least one). The values are typed into the nod approval window by the core, never in this chat.",
    },
    timeout_seconds: {
      type: "number",
      description: `Run timeout in seconds (minimum 1), covering the command only — the native approval prompt waits on its own fixed limit of up to 5 minutes before this starts (default ${CORE_MAX_TIMEOUT_SECONDS}; effective cap ${CORE_MAX_TIMEOUT_SECONDS} so the core reports its own timeout before the adapter stops the run).`,
    },
  },
  required: ["reason", "command", "secrets"],
};

// ---------------------------------------------------------------------------
// Pure helpers

/**
 * Build the protocol v2 request: NAMES and flags only, never a value. The core
 * collects every value itself in its own window, the only approval (S9).
 */
export function buildRequest({ command, reason, cwd, secretNames = [], sudo = false, timeoutSeconds }) {
  const request = {
    version: PROTOCOL_VERSION,
    adapter: { name: ADAPTER_NAME, version: ADAPTER_VERSION },
    reason,
    command,
    cwd,
  };
  if (secretNames.length > 0) request.secrets = [...secretNames];
  if (sudo) request.sudo = true;
  if (timeoutSeconds !== undefined) request.timeout_seconds = timeoutSeconds;
  return request;
}

/** The reason problem for a tool argument, or null when it is valid. */
export function reasonError(reason) {
  const hint = `write, in one line of at most ${MAX_REASON_CHARS} characters, why you run this command`;
  if (typeof reason !== "string" || reason.trim() === "") return `invalid input: reason is required: ${hint}`;
  if (/\p{Cc}/u.test(reason)) return `invalid input: reason must be one line without control characters: ${hint}`;
  if ([...reason].length > MAX_REASON_CHARS) return `invalid input: reason is over ${MAX_REASON_CHARS} characters: ${hint}`;
  return null;
}

function coreHint() {
  return (
    "Update the core with `nod update`, or this adapter by re-running " +
    `\`nod setup --agents ${ADAPTER_NAME}\` (the Claude Code plugin channel), whichever is older.`
  );
}

/** What the command produced before a timeout is kept in the result fields. */
function timeoutNote(resp) {
  return typeof resp.error === "string" && resp.error !== ""
    ? resp.error
    : "the approval window or the command ran out of time";
}

/**
 * A refusal message when the response must not be taken at face value: a
 * version other than the adapter's, a `version_mismatch` from the core, or one
 * of the named error codes. Null when the response is an ordinary result.
 */
export function responseProblem(resp) {
  if (resp.version !== PROTOCOL_VERSION) {
    const v = resp.version;
    const which =
      typeof v === "number" && v < PROTOCOL_VERSION
        ? "Update the core with `nod update`."
        : typeof v === "number" && v > PROTOCOL_VERSION
          ? `Update this adapter by re-running \`nod setup --agents ${ADAPTER_NAME}\` (the Claude Code plugin channel).`
          : coreHint();
    return `protocol mismatch: the core answered with protocol ${v}, this adapter speaks protocol ${PROTOCOL_VERSION}. ${which}`;
  }
  const error = typeof resp.error === "string" ? resp.error : "";
  switch (resp.error_code) {
    case "version_mismatch":
      if (error) return error.startsWith("protocol mismatch:") ? error : `protocol mismatch: ${error}`;
      return `protocol mismatch: the core refused this adapter's protocol version. ${coreHint()}`;
    case "missing_reason":
      return `refused, nothing ran: ${error || "the reason is missing or invalid"}. Call again with a one-line reason of at most ${MAX_REASON_CHARS} characters saying why you run this command.`;
    case "denied":
      return `denied: the user denied the command in nod's window; nothing ran.${error ? ` (${error})` : ""}`;
    case "window_unavailable":
      return `nod's approval window could not open, nothing ran: ${error || "no window available"}`;
    case "timeout":
      return `timeout: ${timeoutNote(resp)}`;
    default:
      return null;
  }
}

/**
 * Validate the arguments shared by both tools (the command and its layout).
 * Mirrors the core's rules so bad input fails closed before the core probe or
 * any long-lived spawn. Fail closed BEFORE anything runs — the error never
 * echoes the command. The layout check runs before the empty check so
 * blank-line padding names its own reason even when the command is nothing but
 * blank lines.
 */
function validateCommand(e) {
  const reason = reasonError(e?.reason);
  if (reason !== null) return { ok: false, error: reason };
  const command = typeof e?.command === "string" ? e.command : null;
  if (command === null) {
    return { ok: false, error: "invalid input: command must be a non-empty string" };
  }
  const unsafeChar = findUnsafeCommandChar(command);
  if (unsafeChar !== null) return { ok: false, error: unsafeChar };
  const unsafeLayout = findUnsafeCommandLayout(command);
  if (unsafeLayout !== null) return { ok: false, error: unsafeLayout };
  if (command.trim() === "") {
    return { ok: false, error: "invalid input: command must be a non-empty string" };
  }
  return { ok: true, command, reason: e.reason };
}

/** Validate the optional timeout shared by both tools (minimum 1 second). */
function validateTimeout(e) {
  if (e?.timeout_seconds === undefined) return { ok: true, timeoutSeconds: undefined };
  const t = e.timeout_seconds;
  if (typeof t !== "number" || !Number.isFinite(t) || t < 1) {
    // Reject sub-second timeouts BEFORE spawning: a fractional value would
    // floor to 0, the core would default to 600 s while the adapter killed the
    // run after ~1 s, orphaning the command's process group.
    return { ok: false, error: "invalid input: timeout_seconds must be at least 1 second" };
  }
  return { ok: true, timeoutSeconds: t };
}

/**
 * T8: reject every argument key the tool's own inputSchema does not declare.
 * A parser that ignores undeclared keys would silently drop them — a stray
 * `secrets` on nod_sudo would run the command as root without the named
 * secret, a stray `sudo` on nod_secrets would run it unelevated. The keys are
 * named, sorted; nothing runs for an unexpected argument (the validators run
 * before any core probe or spawn).
 */
function unexpectedArgumentError(schema, e) {
  const declared = Object.keys(schema.properties);
  const unexpected = Object.keys(e).filter((k) => !declared.includes(k)).sort();
  if (unexpected.length === 0) return null;
  const word = unexpected.length === 1 ? "argument" : "arguments";
  return `invalid input: unexpected ${word}: ${unexpected.join(", ")}`;
}

/**
 * Validate `nod_sudo` input: the command and an optional timeout. The request
 * always asks the core to collect the sudo password (S2).
 */
export function validateSudoInput(e) {
  const base = validateCommand(e);
  if (!base.ok) return base;
  const unexpected = unexpectedArgumentError(SUDO_INPUT_SCHEMA, e);
  if (unexpected) return { ok: false, error: unexpected };
  const timeout = validateTimeout(e);
  if (!timeout.ok) return timeout;
  return {
    ok: true,
    command: base.command,
    reason: base.reason,
    secretNames: [],
    sudo: true,
    timeoutSeconds: timeout.timeoutSeconds,
  };
}

/**
 * Validate `nod_secrets` input: the command, at least one secret NAME, and an
 * optional timeout. Secret NAMES only, deduplicated in first-seen order; the
 * core collects the values itself (S2).
 */
export function validateSecretsInput(e) {
  const base = validateCommand(e);
  if (!base.ok) return base;
  const unexpected = unexpectedArgumentError(SECRETS_INPUT_SCHEMA, e);
  if (unexpected) return { ok: false, error: unexpected };
  if (e.secrets === undefined || (Array.isArray(e.secrets) && e.secrets.length === 0)) {
    return { ok: false, error: "invalid input: secrets must list at least one secret name" };
  }
  if (!Array.isArray(e.secrets) || e.secrets.some((n) => typeof n !== "string")) {
    return { ok: false, error: "invalid input: secrets must be an array of names" };
  }
  for (const name of e.secrets) {
    if (!SECRET_NAME_RE.test(name)) {
      return { ok: false, error: "invalid input: invalid secret name (use letters, digits and _)" };
    }
    if (name.startsWith("NOD_")) {
      return { ok: false, error: "invalid input: the NOD_ secret prefix is reserved" };
    }
  }
  const timeout = validateTimeout(e);
  if (!timeout.ok) return timeout;
  return {
    ok: true,
    command: base.command,
    reason: base.reason,
    secretNames: [...new Set(e.secrets)],
    sudo: false,
    timeoutSeconds: timeout.timeoutSeconds,
  };
}

/**
 * T6 R3-silent-clamp: an explicit timeout_seconds that was clamped (> cap)
 * or floored (fractional) is reported in the tool result. The note names no
 * value: never the command, the requested number or any request field.
 */
function timeoutClampNote(requested) {
  if (requested === undefined) return null;
  if (Math.floor(requested) !== requested) {
    return "note: timeout_seconds was fractional and was floored to whole seconds before running.";
  }
  if (requested > CORE_MAX_TIMEOUT_SECONDS) {
    return `note: timeout_seconds exceeded the effective cap (${CORE_MAX_TIMEOUT_SECONDS} s) and was clamped to it before running.`;
  }
  return null;
}

/**
 * Effective core timeout, always explicit: the request never relies on the
 * core's own default, because the adapter's run timeout must stay above the
 * core deadline (approval window + grace margin) within the 10-min
 * $.process.run cap. Clamped to [1, CORE_MAX_TIMEOUT_SECONDS] seconds; with no
 * request the default is that cap (the agent's commands get the full command
 * budget the 10-min cap allows alongside the 5-min window).
 */
export function resolveTimeoutSeconds(requested) {
  const seconds = requested !== undefined ? Math.floor(requested) : DEFAULT_TIMEOUT_SECONDS;
  return Math.min(Math.max(seconds, 1), CORE_MAX_TIMEOUT_SECONDS);
}

/**
 * $.process.run timeout: the core command timeout plus the core's fixed
 * approval-window limit plus the grace margin, capped at the 10-minute max.
 * Never the 30 s default, because the nod approval windows wait inside
 * the core process BEFORE timeout_seconds starts counting (S5); always above
 * the core's own worst-case deadline so the core times out cleanly and reports
 * instead of being killed (a kill would orphan the command's process group).
 */
function runTimeoutMs(coreTimeoutSeconds) {
  return Math.min(
    coreTimeoutSeconds * 1000 + CORE_APPROVAL_TIMEOUT_MS + RUN_TIMEOUT_GRACE_MS,
    MAX_RUN_TIMEOUT_MS,
  );
}

/** The absolute working directory, or null when the host does not expose it. */
function currentCwd() {
  try {
    if (typeof process !== "undefined" && typeof process.cwd === "function") return process.cwd();
  } catch {
    // Fall through: the caller fails closed without a cwd.
  }
  return null;
}

/** NOD_BIN when the host exposes it, else null (guarded: mods may not see process). */
function envNodBin() {
  try {
    if (typeof process !== "undefined" && process.env) {
      return (process.env.NOD_BIN || "").trim() || null;
    }
  } catch {
    // The mod host need not expose process; fall back to PATH.
  }
  return null;
}

function errorResult(message) {
  return {
    result: JSON.stringify({ ok: false, exit_code: -1, output: "", error: message }),
  };
}

/** errorResult plus an optional clamp note (T6 R3-silent-clamp). */
function errorResultWithNote(message, note) {
  const payload = { ok: false, exit_code: -1, output: "", error: message };
  if (note) payload.note = note;
  return { result: JSON.stringify(payload) };
}

/** Shape the core response: only ok / exit_code / output (/ truncated / error / note). */
function coreResult(resp, note) {
  const problem = responseProblem(resp);
  if (problem !== null) {
    const failed = {
      ok: false,
      exit_code: -1,
      output: "",
      error: problem,
    };
    // Only a timeout keeps what the command produced; every other refusal ran nothing.
    if (resp.version === PROTOCOL_VERSION && resp.error_code === "timeout") {
      if (typeof resp.exit_code === "number") failed.exit_code = resp.exit_code;
      if (typeof resp.output === "string") failed.output = resp.output;
      if (resp.truncated === true) failed.truncated = true;
    }
    if (note) failed.note = note;
    return { result: JSON.stringify(failed) };
  }
  const out = {
    ok: resp.ok === true,
    exit_code: typeof resp.exit_code === "number" ? resp.exit_code : -1,
    output: typeof resp.output === "string" ? resp.output : "",
  };
  if (resp.truncated === true) out.truncated = true;
  if (typeof resp.error === "string" && resp.error !== "") out.error = resp.error;
  if (note) out.note = note;
  return { result: JSON.stringify(out) };
}

// ---------------------------------------------------------------------------
// Core location and execution

/** Locate the core (NOD_BIN or `nod` on PATH) and check protocol v2. */
export async function findCore($) {
  const bin = envNodBin() || "nod";
  let run;
  try {
    run = await $.process.run([bin, "version"], { timeoutMs: VERSION_CHECK_TIMEOUT_MS });
  } catch {
    throw new Error(CORE_NOT_FOUND_MESSAGE);
  }
  if (!run || run.exitCode !== 0) throw new Error(CORE_NOT_FOUND_MESSAGE);
  let info;
  try {
    info = JSON.parse(run.stdout);
  } catch {
    throw new Error(CORE_NOT_FOUND_MESSAGE);
  }
  if (!info || typeof info !== "object" || typeof info.protocol !== "number") {
    throw new Error(CORE_NOT_FOUND_MESSAGE);
  }
  if (info.protocol !== PROTOCOL_VERSION) {
    throw new Error(
      `nod core protocol mismatch: this adapter requires protocol ${PROTOCOL_VERSION}, ` +
        `but the core reports protocol ${info.protocol}. ` +
        (info.protocol < PROTOCOL_VERSION
          ? "Update the core with `nod update`."
          : `Update this adapter by re-running \`nod setup --agents ${ADAPTER_NAME}\` (the Claude Code plugin channel).`),
    );
  }
  return bin;
}

// ---------------------------------------------------------------------------
// Main flow

/**
 * Handle one nod tool call (shared core flow). There is NO harness-side prompt
 * (S4): validation runs first and fails closed (nothing spawned), then the
 * core is located, then `nod exec` runs. Every request carries
 * sudo or secret names, so the core always opens its own
 * native Run/Deny window — that window is the only approval. Returns
 * { result: <json string> } with only the core's redacted output, exit code and
 * ok flag.
 *
 * `deps.now` is injectable for deterministic timeout tests (read OUTSIDE the
 * try so a throwing getter reaches the tool.call .catch, matching the
 * fail-closed guard).
 */
async function runNodHandler(kind, $, e, deps = {}) {
  const now = deps.now ?? (() => Date.now());
  try {
    const parsed = kind === SUDO_TOOL_NAME ? validateSudoInput(e) : validateSecretsInput(e);
    if (!parsed.ok) return errorResult(parsed.error);
    const { command, reason, secretNames, sudo, timeoutSeconds } = parsed;
    // T6 R3-silent-clamp: an explicit timeout that was clamped or floored is
    // reported in the result; the note never carries the requested value.
    const clampNote = timeoutClampNote(timeoutSeconds);

    // No chat prompt: locate the core and run it. The core's native window is
    // the only approval (S4).
    let bin;
    try {
      bin = await findCore($);
    } catch (err) {
      return errorResult(err instanceof Error ? err.message : String(err));
    }

    // The request's core timeout and the adapter's run timeout are always
    // consistent: adapter = window + core + grace, within the 10-min cap.
    const coreTimeoutSeconds = resolveTimeoutSeconds(timeoutSeconds);
    const cwd = deps.cwd ?? currentCwd();
    if (typeof cwd !== "string" || !isAbsolute(cwd)) {
      return errorResult("nod could not determine the absolute working directory; nothing ran");
    }
    const request = buildRequest({ command, reason, cwd, secretNames, sudo, timeoutSeconds: coreTimeoutSeconds });
    const timeoutMs = runTimeoutMs(coreTimeoutSeconds);
    const started = now();
    let run;
    try {
      run = await $.process.run([bin, "exec"], {
        stdin: `${JSON.stringify(request)}\n`,
        timeoutMs,
      });
    } catch (err) {
      const elapsed = now() - started;
      if (elapsed >= timeoutMs - 100) {
        // T6 R4-no-diagnostics: timeout is its own message class.
        return errorResultWithNote(
          `nod run timed out after ${Math.round(timeoutMs / 1000)}s and was stopped; ` +
            "the command may have partially run",
          clampNote,
        );
      }
      // T6 R4-no-diagnostics: spawn failure is its own message class; no
      // stdout/stderr content ever enters the result.
      return errorResult("nod core could not be started (spawn failure)");
    }

    // T6 R3/R4 (round 2): parse the core's stdout FIRST. With the real core,
    // `nod exec` exits 0 with a JSON body for command failure, prompt cancel
    // and empty command, so a valid response object IS the answer whatever the
    // process exit code: pass it through (redacted output/error/exit_code).
    // The numeric abnormal-exit error is the fallback only when there is no
    // valid response — and it never embeds stdout/stderr content, which must
    // not reach the transcript.
    const exitCode = typeof run?.exitCode === "number" ? run.exitCode : -1;
    let resp = null;
    try {
      resp = JSON.parse(run?.stdout ?? "");
    } catch {
      resp = null;
    }
    if (resp && typeof resp === "object" && !Array.isArray(resp) && typeof resp.ok === "boolean") {
      return coreResult(resp, clampNote);
    }
    if (exitCode !== 0) {
      return errorResultWithNote(
        `nod core exec exited abnormally with exit code ${exitCode}`,
        clampNote,
      );
    }
    // Never embed stderr or the request: they must not reach the transcript.
    return errorResultWithNote(
      `nod core exec produced no valid response (exit code ${exitCode})`,
      clampNote,
    );
  } catch (err) {
    // Last-resort fail-closed: the mod never sees secret values, so this
    // message cannot carry one.
    const message = err instanceof Error ? err.message : String(err);
    return errorResult(`${kind} failed: ${message}`);
  }
}

/**
 * Handle one `nod_sudo` call: validate, then run through the core with
 * sudo: true (the core's native window is the only approval; the
 * command runs as root even without a leading `sudo`).
 */
export async function handleNodSudo($, e, deps = {}) {
  return runNodHandler(SUDO_TOOL_NAME, $, e, deps);
}

/**
 * Handle one `nod_secrets` call: validate, then run through the core with
 * secret names (the core's native window is the only approval; the
 * values never transit the mod).
 */
export async function handleNodSecrets($, e, deps = {}) {
  return runNodHandler(SECRETS_TOOL_NAME, $, e, deps);
}

// ---------------------------------------------------------------------------
// Hook wiring (the only part that touches the Claude Code mod API)

export function register(on, deps = {}) {
  // Fail-closed gating (claude plugin validate: "gating hook without .catch"):
  // in the Claude Code mod API a registration has `.catch(handler)` and nothing
  // else, so each tool.call registration takes exactly one .catch. If the hook
  // throws or rejects, the handler's value wins — tool.call returns a deny and
  // nothing is spawned and nothing is asked. There is no tool.check hook (S4):
  // nod's native window is the only approval.
  // `deps` is forwarded to the handlers for unit-test injection only.

  // Register BOTH tools before the first prompt (S1).
  on("session.start", async ($, e, next) => {
    await $.tool.register({
      name: SUDO_TOOL_NAME,
      description: SUDO_TOOL_DESCRIPTION,
      inputSchema: SUDO_INPUT_SCHEMA,
      // Load the full description upfront instead of deferring to tool search.
      isDeferred: false,
    });
    await $.tool.register({
      name: SECRETS_TOOL_NAME,
      description: SECRETS_TOOL_DESCRIPTION,
      inputSchema: SECRETS_INPUT_SCHEMA,
      isDeferred: false,
    });
    return next(e);
  });

  // The tool calls themselves: run through the core, whose native window is
  // the only approval (S1-S4). Each registration's single .catch is the
  // fail-closed guard: even if an internal step ever throws or rejects, the
  // result is a deny and nothing is spawned. `$` is only ever passed to the
  // top-level handler (plugin-directory hook rules).
  on("tool.call", { tool: SUDO_TOOL_EVENT }, async ($, e) => handleNodSudo($, e, deps)).catch(
    () => errorResult(GATING_CALL_FALLBACK_ERROR),
  );
  on("tool.call", { tool: SECRETS_TOOL_EVENT }, async ($, e) => handleNodSecrets($, e, deps)).catch(
    () => errorResult(GATING_CALL_FALLBACK_ERROR),
  );
}