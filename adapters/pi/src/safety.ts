// Approval-safety screening for nod_run commands (pi-rpc-mode S5), ported
// rule-for-rule from the Claude Code mod (adapters/claude-code/nod/hooks/
// register.js, T6 R1-001) so both adapters reject the same commands. Pure
// module: no Pi imports, node --test runs it directly.
//
// Fail-closed input rules (decided and documented in the Claude Code mod):
//  - Terminal control characters: C0 except \n and \t (so ESC, CR, backspace,
//    NUL, ...), DEL (U+007F) and C1 (U+0080–U+009F) are refused — they can
//    make the approved rendering differ from what runs.
//  - Invisible/bidi/format Unicode is refused by Unicode general category
//    (\p{Cf} format, \p{Cs} lone surrogates, \p{Co} private use, \p{Cn}
//    unassigned, \p{Zl}/\p{Zp} U+2028/U+2029), plus explicit ranges for
//    invisible fillers that are not Cf (U+034F, U+115F–U+1160, U+17B4–U+17B5,
//    U+2800, U+3164, U+FFA0) and variation selectors (U+FE00–U+FE0F,
//    U+E0100–U+E01EF). \n and \t stay allowed; visible spaces (U+00A0, U+2003,
//    U+202F, U+3000) stay allowed.
//  - Padding runs: more than 3 consecutive lines containing NO alphanumeric
//    character (blank, whitespace-only, or comment/punctuation-only) are
//    refused, and any single line of more than 200 whitespace characters —
//    not collapsed, because collapsing would make the approved bytes differ
//    from the run bytes.
//  - The end-of-command marker text may not appear inside a command (any
//    "(--- end of command," prefix is refused).
// Errors name the character class and the code point, never the command.

const MAX_CONSECUTIVE_PADDING_LINES = 3;
const MAX_WHITESPACE_LINE_CHARS = 200;

/** The end-of-command marker text (also refused inside commands). */
export const END_MARKER_PREFIX = "(--- end of command,";

// Per-code-point Unicode-property refusals, in check order.
const UNSAFE_CLASS_TESTS: Array<[RegExp, string]> = [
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
// A line counts as padding material when it holds no letter and no digit
// (blank, whitespace-only, or comment/punctuation-only).
const ALNUM_RE = /[\p{L}\p{N}]/u;

function controlCharClass(cp: number): string {
  if (cp === 0x001b) return "ESC";
  if (cp === 0x000d) return "carriage return (CR)";
  if (cp === 0x0008) return "backspace";
  if (cp === 0x0000) return "NUL";
  if (cp === 0x007f) return "DELETE (DEL)";
  if (cp <= 0x1f) return "a C0 control character";
  return "a C1 control character";
}

function hex4(cp: number): string {
  return cp.toString(16).toUpperCase().padStart(4, "0");
}

/**
 * Reject a command that could render differently in the approval UI than it
 * runs, or that carries invisible/bidi/format Unicode. Returns an error
 * message naming the character class and code point (exactly once), or null
 * when the command is clean. The message NEVER contains the command text.
 */
export function findUnsafeCommandChar(command: string): string | null {
  for (const ch of command) {
    const cp = ch.codePointAt(0) as number;
    if (cp === 0x000a || cp === 0x0009) continue; // \n and \t stay allowed
    if (cp <= 0x1f || cp === 0x007f || (cp >= 0x0080 && cp <= 0x009f)) {
      return `invalid input: command contains ${controlCharClass(cp)} (U+${hex4(cp)}); terminal control characters are not allowed`;
    }
    if (cp >= 0xd800 && cp <= 0xdfff) {
      return `invalid input: command contains a lone surrogate (U+${hex4(cp)}); invisible and bidi characters are not allowed`;
    }
    if (INVISIBLE_FILLER_RE.test(ch)) {
      return `invalid input: command contains an invisible filler or variation selector (U+${hex4(cp)}); invisible and bidi characters are not allowed`;
    }
    for (const [re, label] of UNSAFE_CLASS_TESTS) {
      if (re.test(ch)) {
        return `invalid input: command contains ${label} (U+${hex4(cp)}); invisible and bidi characters are not allowed`;
      }
    }
  }
  return null;
}

/**
 * Refuse commands whose layout could push the real end of the command out of
 * view (runs of blank/comment-only/punctuation-only lines, one huge whitespace
 * line) or forge the approval end marker.
 */
export function findUnsafeCommandLayout(command: string): string | null {
  if (command.includes(END_MARKER_PREFIX)) {
    return "invalid input: command contains the approval end-of-command marker text; it is not allowed";
  }
  let run = 0;
  for (const line of command.split("\n")) {
    if (line.trim() === "" && line.length > MAX_WHITESPACE_LINE_CHARS) {
      return `invalid input: command contains a single line of more than ${MAX_WHITESPACE_LINE_CHARS} whitespace characters; whitespace padding is not allowed`;
    }
    if (!ALNUM_RE.test(line)) {
      run += 1;
      if (run > MAX_CONSECUTIVE_PADDING_LINES) {
        return `invalid input: command contains a run of more than ${MAX_CONSECUTIVE_PADDING_LINES} blank or comment-only lines; blank-line padding is not allowed`;
      }
    } else {
      run = 0;
    }
  }
  return null;
}

// Secret names follow the core's rules (core/protocol/protocol.go Validate):
// ^[A-Za-z_][A-Za-z0-9_]*$, the NOD_ prefix is reserved, and duplicates are
// rejected. The adapter validates the same rules BEFORE the RPC approval
// dialog (advisory A2): a name carrying newlines or end-marker text could
// otherwise render a fake command/structure into the title. The error messages
// name the rule but NEVER echo the raw name (the name itself may be hostile).
const SECRET_NAME_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

/**
 * Validate secret NAMES for the RPC request; returns an error message naming
 * the rule (never the name), or null when every name is clean.
 */
export function validateSecretNames(names: string[]): string | null {
  if (!Array.isArray(names)) {
    return "invalid input: secrets must be an array of names";
  }
  const seen = new Set<string>();
  for (const name of names) {
    if (typeof name !== "string" || !SECRET_NAME_RE.test(name)) {
      return "invalid input: invalid secret name (use letters, digits and _, starting with a letter or _)";
    }
    if (name.startsWith("NOD_")) {
      return "invalid input: the NOD_ secret prefix is reserved";
    }
    if (seen.has(name)) {
      return "invalid input: duplicate secret name";
    }
    seen.add(name);
  }
  return null;
}

/** A word-boundary `sudo` token (warning only, never a block). */
export function hasSudoToken(command: string): boolean {
  return /(^|[^A-Za-z0-9_])sudo([^A-Za-z0-9_]|$)/i.test(command);
}

/** The end-of-command marker text, with the exact character count. */
export function endMarkerText(command: string): string {
  return `(--- end of command, ${command.length} chars ---)`;
}