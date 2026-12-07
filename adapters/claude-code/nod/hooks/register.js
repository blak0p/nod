// nod — Claude Code mod (plugin) for the nod secrets broker.
//
// Registers the `nod_run` tool (mcp__nod__nod_run), forces the permission
// decision to `ask` in every permission mode, and runs the command through the
// nod core only after the user explicitly picks "Run" in a $.ui.ask dialog
// (Deny is FIRST/preselected, so a bare Enter never approves — Log L5a).
//
// Secret values and the sudo password NEVER enter Claude Code (odd/tasks/
// claude-code-adapter.md, S1-S3): the request carries secret NAMES and flags
// only (collect_secrets / collect_sudo_password, protocol v1, core commit
// 940eb10); the core collects the values itself in a native masked dialog
// (zenity / systemd-ask-password / NOD_ASKPASS_PROGRAM) and returns only
// redacted output. Everything the mod returns is persisted in
// ~/.claude/projects/*.jsonl and model-visible (L5b), so the result holds
// only ok / exit_code / output (/ truncated / error) — never the request.
//
// Process API: $.process.run with one-shot stdin, verified on 2.1.318 (L5c);
// $.process.open (2.1.336+) is not needed. $.process.run defaults to a 30 s
// timeout and caps at 10 min (S5): the native dialogs wait INSIDE the core
// process, so the run timeout defaults to the 10-minute cap, never 30 s, and
// a timeout yields a clear ok:false result. The adapter always keeps a grace
// margin over the core's own timeout (core capped at 595 s, adapter allows
// core + 5 s within the 10-min max), so the core times out cleanly and reports
// instead of being killed — killing `nod exec` would orphan the command's
// process group.

export const TOOL_NAME = "nod_run";
// Full tool name: mcp__<plugin name>__<registered name>.
export const TOOL_EVENT = "mcp__nod__nod_run";

export const PROTOCOL_VERSION = 1;

// $.process.run: default 30 s, max 10 min (S5). The core enforces
// timeout_seconds itself (covering the native dialogs); the adapter clamps to
// what $.process.run allows.
export const DEFAULT_TIMEOUT_SECONDS = 600;
export const MAX_RUN_TIMEOUT_MS = 600_000;
// Grace margin: the adapter's $.process.run timeout is always the core timeout
// plus this margin (capped at MAX_RUN_TIMEOUT_MS), so the core reaches its own
// deadline first and reports the timeout cleanly. Killing `nod exec` mid-run
// would orphan the command's process group.
export const RUN_TIMEOUT_GRACE_MS = 5_000;
// The core timeout is capped below the 10-min max so the grace margin fits.
export const CORE_MAX_TIMEOUT_SECONDS =
  DEFAULT_TIMEOUT_SECONDS - RUN_TIMEOUT_GRACE_MS / 1000; // 595
const VERSION_CHECK_TIMEOUT_MS = 10_000;

// Approval (S2): Deny is the FIRST option, so the cursor preselects it and a
// bare Enter never approves; Run needs an explicit move + Enter (L5a).
export const APPROVE_LABEL = "Run";
export const DENY_LABEL = "Deny";
export const APPROVAL_OPTIONS = [DENY_LABEL, APPROVE_LABEL];

export const CORE_NOT_FOUND_MESSAGE =
  "nod core not found: install it with `cd core && go build -o ~/.local/bin/nod ./cmd/nod` or set NOD_BIN.";
const DENIED_ERROR = "denied by the user: the command was not run";

const SECRET_NAME_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

export const INPUT_SCHEMA = {
  type: "object",
  properties: {
    command: {
      type: "string",
      description:
        "The shell command to run; refer to secrets as $NAME so their values never appear in the command text.",
    },
    secrets: {
      type: "array",
      items: { type: "string" },
      description:
        "Env-var NAMES whose values must be injected. The values are typed into a native masked dialog by the nod core, never in this chat.",
    },
    sudo: {
      type: "boolean",
      description:
        "True when the command uses sudo. The password is typed into a native masked dialog by the nod core, never in this chat.",
    },
    timeout_seconds: {
      type: "number",
      description: `Run timeout in seconds (minimum 1), covering the native prompts and the command (default ${DEFAULT_TIMEOUT_SECONDS}; effective cap ${CORE_MAX_TIMEOUT_SECONDS} so the core reports its own timeout before the adapter stops the run).`,
    },
  },
  required: ["command"],
};

// ---------------------------------------------------------------------------
// Pure helpers

/**
 * The approval question: the exact, complete command (with a char-count
 * end-marker so any truncation is visible — L5a/S6a), the secret NAMES (never
 * values) and whether sudo is needed. The question text is not persisted in
 * the session transcript (L5b), and it holds no secret values anyway.
 */
export function buildApprovalQuestion({ command, secretNames = [], sudo = false }) {
  const lines = [
    "nod_run: run this command?",
    "",
    command,
    "",
    `(--- end of command, ${command.length} chars ---)`,
  ];
  if (secretNames.length > 0) {
    lines.push(
      "",
      `Secret names to collect: ${secretNames.join(", ")}`,
      "(values are typed into a native dialog, never here)",
    );
  }
  lines.push("", `Sudo: ${sudo ? "yes" : "no"}`);
  return lines.join("\n");
}

/** Only an exact "Run" approves; anything else (dismiss, reject, -p, free text) denies. */
export function isApproved(answer) {
  return answer === APPROVE_LABEL;
}

/**
 * Build the protocol v1 request: NAMES and flags only. It never carries a
 * `secrets` map or `sudo_password` — the core collects the values itself
 * through the configured native prompt program (S3/S4, core 940eb10).
 */
export function buildRequest({ command, secretNames = [], sudo = false, timeoutSeconds }) {
  const request = { version: PROTOCOL_VERSION, command };
  if (secretNames.length > 0) request.collect_secrets = [...secretNames];
  if (sudo) request.collect_sudo_password = true;
  if (timeoutSeconds !== undefined) request.timeout_seconds = timeoutSeconds;
  return request;
}

/** Validate the tool input; mirrors the core's rules so bad input fails closed early. */
function validateInput(e) {
  const command = typeof e?.command === "string" ? e.command : null;
  if (command === null || command.trim() === "") {
    return { ok: false, error: "invalid input: command must be a non-empty string" };
  }
  let secretNames = [];
  if (e.secrets !== undefined) {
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
    secretNames = [...new Set(e.secrets)];
  }
  let sudo = false;
  if (e.sudo !== undefined) {
    if (typeof e.sudo !== "boolean") {
      return { ok: false, error: "invalid input: sudo must be a boolean" };
    }
    sudo = e.sudo;
  }
  let timeoutSeconds;
  if (e.timeout_seconds !== undefined) {
    const t = e.timeout_seconds;
    if (typeof t !== "number" || !Number.isFinite(t) || t < 1) {
      // Reject sub-second timeouts BEFORE approval: a fractional value would
      // floor to 0, the core would default to 600 s while the adapter killed
      // the run after ~1 s, orphaning the command's process group.
      return { ok: false, error: "invalid input: timeout_seconds must be at least 1 second" };
    }
    timeoutSeconds = t;
  }
  return { ok: true, command, secretNames, sudo, timeoutSeconds };
}

/**
 * Effective core timeout, always explicit: the request never relies on the
 * core's own 600 s default, because the adapter's run timeout must stay above
 * the core deadline (grace margin) within the 10-min $.process.run cap.
 * Clamped to [1, CORE_MAX_TIMEOUT_SECONDS] seconds.
 */
export function resolveTimeoutSeconds(requested) {
  const seconds = requested !== undefined ? Math.floor(requested) : DEFAULT_TIMEOUT_SECONDS;
  return Math.min(Math.max(seconds, 1), CORE_MAX_TIMEOUT_SECONDS);
}

/**
 * $.process.run timeout: the core timeout plus the grace margin, capped at the
 * 10-minute max. Never the 30 s default, because the native secret/sudo
 * dialogs wait inside the core process (S5); always above the core's own
 * deadline so the core times out cleanly and reports instead of being killed
 * (a kill would orphan the command's process group).
 */
function runTimeoutMs(coreTimeoutSeconds) {
  return Math.min(coreTimeoutSeconds * 1000 + RUN_TIMEOUT_GRACE_MS, MAX_RUN_TIMEOUT_MS);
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

/** Shape the core response: only ok / exit_code / output (/ truncated / error). */
function coreResult(resp) {
  const out = {
    ok: resp.ok === true,
    exit_code: typeof resp.exit_code === "number" ? resp.exit_code : -1,
    output: typeof resp.output === "string" ? resp.output : "",
  };
  if (resp.truncated === true) out.truncated = true;
  if (typeof resp.error === "string" && resp.error !== "") out.error = resp.error;
  return { result: JSON.stringify(out) };
}

// ---------------------------------------------------------------------------
// Core location and execution

/** Locate the core (NOD_BIN or `nod` on PATH) and check protocol v1. */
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
        `but the core reports protocol ${info.protocol}. Update the core.`,
    );
  }
  return bin;
}

// ---------------------------------------------------------------------------
// Main flow

/**
 * Handle one `nod_run` tool call. Order: validate input, ask approval
 * (Deny-first; a deny spawns NO process at all, not even the version probe),
 * then locate the core, then run it. Returns { result: <json string> } with
 * only the core's redacted output, exit code and ok flag.
 *
 * `deps.now` is injectable for deterministic timeout tests.
 */
export async function handleNodRun($, e, deps = {}) {
  const now = deps.now ?? (() => Date.now());
  try {
    const parsed = validateInput(e);
    if (!parsed.ok) return errorResult(parsed.error);
    const { command, secretNames, sudo, timeoutSeconds } = parsed;

    // Approval first: anything but an exact "Run" denies and nothing spawns.
    const question = buildApprovalQuestion({ command, secretNames, sudo });
    let answer = null;
    try {
      // Resolves to the picked label; rejects on dismiss, on rejection and in
      // `claude -p` / non-interactive runs — all of which must deny (S2).
      answer = await $.ui.ask(question, APPROVAL_OPTIONS);
    } catch {
      answer = null;
    }
    if (!isApproved(answer)) return errorResult(DENIED_ERROR);

    // Only after an explicit Run: locate the core, then exec.
    let bin;
    try {
      bin = await findCore($);
    } catch (err) {
      return errorResult(err instanceof Error ? err.message : String(err));
    }

    // The request's core timeout and the adapter's run timeout are always
    // consistent: adapter = core + grace, within the 10-min cap.
    const coreTimeoutSeconds = resolveTimeoutSeconds(timeoutSeconds);
    const request = buildRequest({ command, secretNames, sudo, timeoutSeconds: coreTimeoutSeconds });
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
        return errorResult(
          `nod run timed out after ${Math.round(timeoutMs / 1000)}s and was stopped; ` +
            "the command may have partially run",
        );
      }
      return errorResult("nod core could not run the command");
    }

    let resp;
    try {
      resp = JSON.parse(run?.stdout ?? "");
    } catch {
      // Never embed stderr or the request: they must not reach the transcript.
      return errorResult("nod core exec produced no valid response");
    }
    if (!resp || typeof resp !== "object" || Array.isArray(resp) || typeof resp.ok !== "boolean") {
      return errorResult("nod core exec produced no valid response");
    }
    return coreResult(resp);
  } catch (err) {
    // Last-resort fail-closed: the mod never sees secret values, so this
    // message cannot carry one.
    const message = err instanceof Error ? err.message : String(err);
    return errorResult(`nod_run failed: ${message}`);
  }
}

// ---------------------------------------------------------------------------
// Hook wiring (the only part that touches the Claude Code mod API)

export function register(on) {
  // Register the tool before the first prompt (S1).
  on("session.start", async ($, e, next) => {
    await $.tool.register({
      name: TOOL_NAME,
      description:
        "Run a shell command with secret environment variables injected or via sudo, " +
        "after the user approves it in this chat. Secret values and the sudo password " +
        "are typed into a native masked dialog by the nod core and never enter the " +
        "chat; the agent only sees the output with every secret redacted. Reference " +
        "secrets as $NAME and list the names in secrets; set sudo: true when the " +
        "command uses sudo. Never ask the user to paste a secret in chat.",
      inputSchema: INPUT_SCHEMA,
      // Load the full description upfront instead of deferring to tool search.
      isDeferred: false,
    });
    return next(e);
  });

  // Force the permission decision to "ask" so no permission mode auto-allows
  // nod_run (S2).
  on("tool.check", { tool: TOOL_EVENT }, async () => ({
    decision: "ask",
    reason: "nod_run always asks for approval; it is never auto-allowed in any permission mode",
  }));

  // The tool call itself: approve in chat, run through the core (S1-S3, S5).
  on("tool.call", { tool: TOOL_EVENT }, async ($, e) => handleNodRun($, e));
}