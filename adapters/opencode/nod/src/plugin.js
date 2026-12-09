// The nod OpenCode plugin: registers the `nod_run` tool (S1) and runs the
// approval flow: OpenCode permission prompt (S2, L9) → out-of-band core
// request (S3) → cancel (S4). Every call asks; nothing is remembered
// between calls.
// Pure module: no @opencode/plugin import (Plugin.define is the identity,
// L4.3; index.js exports the definition directly), so node --test needs no
// dependencies. Core execution and the approval wait are injectable deps for
// the tests.

import { findCore, runExec, SpawnAbortedError } from "./core.js";
import { buildRequest, formatResult } from "./request.js";
import {
  approveViaPermission,
  registerAlwaysAskHook,
  CANCELLED_WHILE_RUNNING_MESSAGE,
  CANCELLED_NOTHING_RAN_MESSAGE,
} from "./approval.js";

export const TOOL_DESCRIPTION =
  "Run a shell command with secret environment variables injected or via sudo, " +
  "after the user approves the exact command in OpenCode's permission prompt. The agent only " +
  "sees the output with every secret value redacted.";

/** Same arguments as the Pi tool (adapters/pi/src/index.ts): S1. */
export const TOOL_INPUT_SCHEMA = {
  type: "object",
  properties: {
    command: {
      type: "string",
      description: "The shell command to run; refer to secrets as $NAME.",
    },
    secrets: {
      type: "array",
      items: { type: "string" },
      description:
        "Env-var NAMES whose values must be injected (collected by the core in a native masked dialog, never stored, never seen by the agent).",
    },
    sudo: {
      type: "boolean",
      description: "True when the command uses sudo.",
    },
    timeout_seconds: {
      type: "number",
      description: "Run timeout in seconds (core default: 600).",
    },
  },
  required: ["command"],
  additionalProperties: false,
};

const SECRET_NAME_RE = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** Validate the tool input; fail closed BEFORE any approval or core (S2). */
function validateInput(e) {
  if (!e || typeof e !== "object") {
    return { ok: false, error: "invalid input: expected an object" };
  }
  const command = typeof e.command === "string" ? e.command : null;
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
      return { ok: false, error: "invalid input: timeout_seconds must be at least 1 second" };
    }
    timeoutSeconds = Math.floor(t);
  }
  // Optional explicit cwd (fallback source only; the tool schema keeps the
  // exact Pi-tool arguments — S1).
  let cwdArg;
  if (e.cwd !== undefined) {
    if (typeof e.cwd !== "string") {
      return { ok: false, error: "invalid input: cwd must be a string" };
    }
    cwdArg = e.cwd;
  }
  return { ok: true, command, secretNames, sudo, timeoutSeconds, cwdArg };
}

/**
 * The folder the command runs in — what the form shows is what runs. The
 * v2.5.0 execute context has NO directory field (spike NOTES (b)) and there
 * is no ctx.cwd in the plugin context (verifier finding 2), so: an execute
 * context directory field if a future version provides one, else the
 * session's location directory (ctx.location.directory), else an explicit
 * cwd tool argument, else undefined (the request then carries no cwd —
 * never the OpenCode server's own process.cwd()).
 */
function resolveCwd(ctx, context, cwdArg) {
  const fromContext = context?.directory;
  if (typeof fromContext === "string" && fromContext !== "") return fromContext;
  const fromLocation = ctx?.location?.directory;
  if (typeof fromLocation === "string" && fromLocation !== "") return fromLocation;
  if (typeof cwdArg === "string" && cwdArg !== "") return cwdArg;
  return undefined;
}

/**
 * Handle one `nod_run` call: validate, approve through OpenCode's permission
 * prompt (S2), then locate the core and run it out of band (S3). Returns the
 * tool result with only the core's redacted output, exit code and ok flag
 * (S1).
 */
export async function executeNodRun(ctx, params, context, deps = {}) {
  const parsed = validateInput(params);
  if (!parsed.ok) throw new Error(parsed.error);
  const { command, secretNames, sudo, timeoutSeconds, cwdArg } = parsed;
  const cwd = resolveCwd(ctx, context, cwdArg);

  // Locate and validate the core BEFORE asking the user (R4-findcore-after-
  // approval-uncached): a missing or protocol-mismatched core fails before
  // the prompt is raised, not after the user answered. The probe is tied to
  // context.signal and capped (core.js findCore). Nothing is spawned for
  // `nod exec` until the user approved.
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

  // S2: approval on every call through OpenCode's own permission prompt;
  // nothing is remembered between calls. Permission errors (decline, rejection
  // with feedback, any error) propagate as-is — never tool output. The wait
  // races context.signal (S4): abort while pending rejects the lingering
  // request and throws the cancellation (nothing runs, now or later).
  await approveViaPermission({
    ctx,
    sessionID: context.sessionID,
    agent: context.agent,
    messageID: context.messageID,
    callID: context.id,
    command,
    secretNames,
    sudo,
    cwd,
    signal: context.signal,
  });
  // Aborted after the approval but before anything was spawned: report
  // that NOTHING ran (verifier suggestion 6), not "may have partially run".
  if (context.signal?.aborted) {
    throw new Error(CANCELLED_NOTHING_RAN_MESSAGE);
  }

  // Only an explicit approval gets here: exec (S3: the request carries
  // NAMES/flags only; the core collects values out of band).
  const request = buildRequest({ command, secretNames, sudo, timeoutSeconds, cwd });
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
      // S4: abort while the command runs — the child was terminated (the
      // core kills the whole process tree); it may have partially run.
      throw new Error(CANCELLED_WHILE_RUNNING_MESSAGE);
    }
    throw err instanceof Error ? err : new Error(String(err));
  }

  // S1: return only the core's redacted output, exit code and ok flag.
  return {
    content: [{ type: "text", text: formatResult(resp) }],
    metadata: { ok: resp.ok === true, exit_code: resp.exit_code },
  };
}

/**
 * Build the plugin definition `{ id: "nod", setup(ctx) }` (S1). `deps`
 * override core execution / approval timing for tests; index.js passes none.
 */
export function createNodPlugin(deps = {}) {
  return {
    id: "nod",
    setup(ctx) {
      // S1: register the tool with ctx.tool.transform → editor.add; no
      // namespace, so the effective name stays `nod_run` (L4.3). Approval is
      // the explicit ctx.permission.assert in execute (S2) with no `save`, so
      // "always" never persists a rule (L4.4). The evaluate hook below forces
      // `ask` for nod_run on every call (L2): an environment whose evaluation
      // would resolve nod_run to `allow` (observed live 2026-12-09) must still
      // prompt — the hook runs after saved rules merge (NOTES (d)).
      registerAlwaysAskHook(ctx);
      ctx.tool.transform((editor) => {
        editor.add({
          name: "nod_run",
          description: TOOL_DESCRIPTION,
          input: TOOL_INPUT_SCHEMA,
          // T3 bug (2026-12-09): OpenCode v2.5.0 defaults every tool to Code
          // Mode (defaultCodeMode = tool.options?.codemode !== false,
          // packages/core/src/tool/runtime.ts:384), so a Code Mode agent
          // reached nod_run only inside the `execute` tool and the approval
          // never surfaced to the user. options.codemode === false
          // (packages/schema/src/tool.ts:51) offers the tool directly
          // (packages/core/src/tool.ts:637), so the model calls nod_run and
          // the permission flow runs as designed.
          options: { codemode: false },
          execute: (params, context) => executeNodRun(ctx, params, context, deps),
        });
      });
    },
  };
}