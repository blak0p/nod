// The nod OpenCode plugin: registers exactly two tools — `nod_sudo` (runs a
// command as root) and `nod_secrets` (runs a command with named secret
// environment variables) — S1. Every call of either tool opens nod's own
// native approval window (Run/Deny), which is the ONLY approval: the plugin
// asks OpenCode for no permission and registers no permission hook (S4).
// Nothing is remembered between calls.
//
// Pure module: no @opencode/plugin import (Plugin.define is the identity,
// L4.3; index.js exports the definition directly), so node --test needs no
// dependencies. Core execution is an injectable dep for the tests.

import { findCore, runExec, SpawnAbortedError } from "./core.js";
import { buildRequest, formatResult, reasonError, responseProblem } from "./request.js";
import { isAbsolute } from "node:path";
import {
  CANCELLED_WHILE_RUNNING_MESSAGE,
  CANCELLED_NOTHING_RAN_MESSAGE,
} from "./approval.js";

export const SUDO_TOOL_DESCRIPTION =
  "Run a shell command as root, after the user approves the exact command in nod's " +
  "native window. The command is executed elevated even when it does not start with " +
  "`sudo`. The agent only sees the output. You must give a `reason`: one line, at most " +
  "200 characters, saying why you run this command. Commands run in sh on Linux/macOS and in PowerShell on Windows.";

export const SECRETS_TOOL_DESCRIPTION =
  "Run a shell command with secret environment variables injected, after the user " +
  "approves the exact command and secret names in nod's native window. The agent " +
  "sends only the secret NAMES: the core collects the values in masked fields of " +
  "its window and they are never shown to the agent. You must give a `reason`: one line, at " +
  "most 200 characters, saying why you run this command. Secrets reach the command as environment variables named exactly as requested: reference them as `$NAME` (sh, Linux/macOS) or `$env:NAME` (PowerShell, Windows). Commands run in sh on Linux/macOS and in PowerShell on Windows.";

const REASON_PROPERTY = {
  type: "string",
  maxLength: 200,
  description:
    "Required. One line, at most 200 characters: why you run this command. The user reads it above the command in nod's window.",
};

/** Arguments for `nod_sudo` (S1): the command and an optional timeout. */
export const SUDO_TOOL_INPUT_SCHEMA = {
  type: "object",
  properties: {
    command: {
      type: "string",
      description: "The shell command to run as root (sh on Linux/macOS, PowerShell on Windows).",
    },
    reason: REASON_PROPERTY,
    timeout_seconds: {
      type: "number",
      description: "Run timeout in seconds (core default: 600).",
    },
  },
  required: ["command", "reason"],
  additionalProperties: false,
};

/** Arguments for `nod_secrets` (S1): the command, the secret NAMES, optional timeout. */
export const SECRETS_TOOL_INPUT_SCHEMA = {
  type: "object",
  properties: {
    command: {
      type: "string",
      description: "The shell command to run, in sh on Linux/macOS or PowerShell on Windows; reference secrets as $NAME (sh) or $env:NAME (PowerShell).",
    },
    reason: REASON_PROPERTY,
    secrets: {
      type: "array",
      items: { type: "string" },
      minItems: 1,
      description:
        "Env-var NAMES whose values must be injected, exactly as the command references them (collected by the core in a masked field of its window, never stored, never seen by the agent).",
    },
    timeout_seconds: {
      type: "number",
      description: "Run timeout in seconds (core default: 600).",
    },
  },
  required: ["command", "reason", "secrets"],
  additionalProperties: false,
};

const SECRET_NAME_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

const COMMAND_ERROR = "invalid input: command must be a non-empty string";
const TIMEOUT_ERROR = "invalid input: timeout_seconds must be at least 1 second";

/**
 * T8: reject every argument key the tool's own inputSchema does not declare.
 * A parser that ignores undeclared keys would silently drop them — a stray
 * `secrets` on the sudo tool would run the command as root without the named
 * secret, a stray `sudo` on the secrets tool would run it unelevated. The
 * keys are named, sorted; nothing runs for an unexpected argument.
 */
function unexpectedArgumentError(schema, e) {
  const declared = Object.keys(schema.properties);
  const unexpected = Object.keys(e).filter((k) => !declared.includes(k)).sort();
  if (unexpected.length === 0) return null;
  const word = unexpected.length === 1 ? "argument" : "arguments";
  return `invalid input: unexpected ${word}: ${unexpected.join(", ")}`;
}

/** The optional arguments shared by both tools (timeout). */
function parseOptional(e) {
  let timeoutSeconds;
  if (e.timeout_seconds !== undefined) {
    const t = e.timeout_seconds;
    if (typeof t !== "number" || !Number.isFinite(t) || t < 1) {
      return { ok: false, error: TIMEOUT_ERROR };
    }
    timeoutSeconds = Math.floor(t);
  }
  return { ok: true, timeoutSeconds };
}

function parseCommand(e) {
  if (!e || typeof e !== "object") {
    return { ok: false, error: "invalid input: expected an object" };
  }
  const command = typeof e.command === "string" ? e.command : null;
  if (command === null || command.trim() === "") {
    return { ok: false, error: COMMAND_ERROR };
  }
  const badReason = reasonError(e.reason);
  if (badReason) return { ok: false, error: badReason };
  return { ok: true, command, reason: e.reason };
}

/** Validate `nod_sudo` input; fail closed BEFORE any core probe or spawn (S5). */
function parseSudoInput(e) {
  const base = parseCommand(e);
  if (!base.ok) return base;
  const unexpected = unexpectedArgumentError(SUDO_TOOL_INPUT_SCHEMA, e);
  if (unexpected) return { ok: false, error: unexpected };
  const rest = parseOptional(e);
  if (!rest.ok) return rest;
  return { ok: true, command: base.command, reason: base.reason, ...rest };
}

/**
 * Validate `nod_secrets` input; fail closed BEFORE any core probe or spawn
 * (S5). Secret NAMES only, deduplicated in first-seen order.
 */
function parseSecretsInput(e) {
  const base = parseCommand(e);
  if (!base.ok) return base;
  const unexpected = unexpectedArgumentError(SECRETS_TOOL_INPUT_SCHEMA, e);
  if (unexpected) return { ok: false, error: unexpected };
  if (e.secrets === undefined) {
    return { ok: false, error: "invalid input: secrets must list at least one secret name" };
  }
  if (!Array.isArray(e.secrets) || e.secrets.some((n) => typeof n !== "string")) {
    return { ok: false, error: "invalid input: secrets must be an array of names" };
  }
  if (e.secrets.length === 0) {
    return { ok: false, error: "invalid input: secrets must list at least one secret name" };
  }
  for (const name of e.secrets) {
    if (!SECRET_NAME_RE.test(name)) {
      return { ok: false, error: "invalid input: invalid secret name (use letters, digits and _)" };
    }
    if (name.startsWith("NOD_")) {
      return { ok: false, error: "invalid input: the NOD_ secret prefix is reserved" };
    }
  }
  const rest = parseOptional(e);
  if (!rest.ok) return rest;
  return { ok: true, command: base.command, reason: base.reason, secretNames: [...new Set(e.secrets)], ...rest };
}

/**
 * The folder the command runs in — what the window shows is what runs. The
 * v2.5.0 execute context has NO directory field (spike NOTES (b)) and there
 * is no ctx.cwd in the plugin context (verifier finding 2), so: an execute
 * context directory field if a future version provides one, else the
 * session's location directory (ctx.location.directory), else undefined (the
 * call is refused (cwd is required) — never the OpenCode server's own
 * process.cwd()). `cwd` is NOT a tool argument (T8): the schema keeps the
 * exact two-tool arguments (S1) and no caller supplies it as a tool input.
 */
function resolveCwd(ctx, context) {
  const fromContext = context?.directory;
  if (typeof fromContext === "string" && fromContext !== "") return fromContext;
  const fromLocation = ctx?.location?.directory;
  if (typeof fromLocation === "string" && fromLocation !== "") return fromLocation;
  return undefined;
}

/**
 * Run one already-validated nod call: locate the core, then run it out of
 * band. There is NO harness-side prompt (S4): nod's native window is the only
 * approval, so a call goes straight from validation to the core. Returns the
 * tool result with only the core's redacted output, exit code and ok flag
 * (S1).
 */
async function runTool(ctx, context, deps, parsed, buildCoreRequest) {
  const cwd = resolveCwd(ctx, context);
  // The core requires an absolute cwd and the window shows it: without a
  // directory source, refuse rather than guess the server's own folder.
  if (typeof cwd !== "string" || !isAbsolute(cwd)) {
    throw new Error(
      "nod needs the session's absolute working directory, and OpenCode did not provide one; nothing ran.",
    );
  }

  // Locate and validate the core before anything else so a missing or
  // protocol-mismatched core fails fast. The probe is tied to context.signal
  // and capped (core.js findCore). Nothing is spawned for `nod exec` until
  // the core asked the user in its own window.
  const find = deps.findCore ?? findCore;
  let found;
  try {
    // findCore(env, opts): env selects NOD_BIN/PATH; the signal binds to opts.
    found = await find(process.env, { signal: context.signal });
  } catch (err) {
    if (context.signal?.aborted) {
      // Aborted before anything ran: report that nothing ran.
      throw new Error(CANCELLED_NOTHING_RAN_MESSAGE);
    }
    throw err instanceof Error ? err : new Error(String(err));
  }

  // Aborted after the core probe but before anything was spawned: report
  // that NOTHING ran, not "may have partially run".
  if (context.signal?.aborted) {
    throw new Error(CANCELLED_NOTHING_RAN_MESSAGE);
  }

  // Exec: the request carries NAMES/flags only; the core collects values and
  // asks Run/Deny in its own native window (S2).
  const request = buildCoreRequest({ cwd });
  const run = deps.runExec ?? runExec;
  let resp;
  try {
    resp = await run(found.bin, request, context.signal);
  } catch (err) {
    if (context.signal?.aborted) {
      if (err instanceof SpawnAbortedError) {
        // Nothing was ever spawned: report that nothing ran.
        throw new Error(CANCELLED_NOTHING_RAN_MESSAGE);
      }
      // Abort while the command runs — the child was terminated (the core
      // kills the whole process tree); it may have partially run.
      throw new Error(CANCELLED_WHILE_RUNNING_MESSAGE);
    }
    throw err instanceof Error ? err : new Error(String(err));
  }

  // Protocol v2: refuse on a version mismatch or a named error code.
  const problem = responseProblem(resp);
  if (problem) throw new Error(problem);

  // S1: return only the core's redacted output, exit code and ok flag.
  return {
    content: [{ type: "text", text: formatResult(resp) }],
    metadata: { ok: resp.ok === true, exit_code: resp.exit_code },
  };
}

/**
 * Handle one `nod_sudo` call: validate, then run the command through the core
 * with `sudo: true` (the core's native window is the approval).
 */
export async function executeNodSudo(ctx, params, context, deps = {}) {
  const parsed = parseSudoInput(params);
  if (!parsed.ok) throw new Error(parsed.error);
  return runTool(ctx, context, deps, parsed, ({ cwd }) =>
    buildRequest({
      command: parsed.command,
      reason: parsed.reason,
      sudo: true,
      timeoutSeconds: parsed.timeoutSeconds,
      cwd,
    }),
  );
}

/**
 * Handle one `nod_secrets` call: validate, then run the command through the
 * core with `secrets` names (the core's native window is the
 * approval; values never transit the plugin).
 */
export async function executeNodSecrets(ctx, params, context, deps = {}) {
  const parsed = parseSecretsInput(params);
  if (!parsed.ok) throw new Error(parsed.error);
  return runTool(ctx, context, deps, parsed, ({ cwd }) =>
    buildRequest({
      command: parsed.command,
      reason: parsed.reason,
      secretNames: parsed.secretNames,
      timeoutSeconds: parsed.timeoutSeconds,
      cwd,
    }),
  );
}

/**
 * Build the plugin definition `{ id: "nod", setup(ctx) }` (S1). `deps`
 * override core execution for tests; index.js passes none.
 */
export function createNodPlugin(deps = {}) {
  return {
    id: "nod",
    setup(ctx) {
      // S1: register the two tools with ctx.tool.transform → editor.add; no
      // namespace, so the effective names stay `nod_sudo` and `nod_secrets`.
      // S4: no permission hook and no permission.assert anywhere — nod's
      // native window is the only approval.
      ctx.tool.transform((editor) => {
        editor.add({
          name: "nod_sudo",
          description: SUDO_TOOL_DESCRIPTION,
          input: SUDO_TOOL_INPUT_SCHEMA,
          // OpenCode v2.5.0 defaults every tool to Code Mode
          // (defaultCodeMode = tool.options?.codemode !== false,
          // packages/core/src/tool/runtime.ts:384), so a Code Mode agent
          // reaches the tool only inside the `execute` tool. options.codemode
          // === false (packages/schema/src/tool.ts:51) offers it directly
          // (packages/core/src/tool.ts:637).
          options: { codemode: false },
          execute: (params, context) => executeNodSudo(ctx, params, context, deps),
        });
        editor.add({
          name: "nod_secrets",
          description: SECRETS_TOOL_DESCRIPTION,
          input: SECRETS_TOOL_INPUT_SCHEMA,
          options: { codemode: false },
          execute: (params, context) => executeNodSecrets(ctx, params, context, deps),
        });
      });
    },
  };
}
