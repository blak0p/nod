// Body of the two nod tools (mode gate, validation, one core call), free of
// any Pi package import so node --test can load it: src/tools.ts builds one
// execute per tool (kind "sudo" | "secrets") and src/index.ts injects the real
// core. The adapter has no approval UI and collects no value: the request
// carries secret NAMES and flags only, and the core's own window is the only
// approval, in every Pi mode (tui and rpc alike).

import { isAbsolute, resolve } from "node:path";
import { findCore, runExec } from "./core.ts";
import type { CoreResponse } from "./core.ts";
import { buildRequest, formatResult, reasonError, responseProblem } from "./request.ts";
import { findUnsafeCommandChar, findUnsafeCommandLayout, validateSecretNames } from "./safety.ts";
import { modeAllowsTool } from "./mode.ts";

export const NO_UI_MESSAGE =
  "nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.";

/** An abort while the command runs. */
export const CANCELLED_MESSAGE =
  "Cancelled: the command was stopped while running and may have partially run.";

/** An abort before anything was spawned. */
export const ABORTED_MESSAGE = "Cancelled: the call was aborted before it ran; nothing ran.";

/** The two nod tools share one execute factory; the kind selects the request. */
export type NodToolKind = "sudo" | "secrets";

/** Injectable core calls (tests); the defaults are the real ones from core.ts. */
export interface NodCoreDeps {
  findCore?: (env?: NodeJS.ProcessEnv) => Promise<{ bin: string; version: unknown }>;
  runExec?: (bin: string, request: unknown, signal?: AbortSignal) => Promise<CoreResponse>;
}

interface ValidatedParams {
  command: string;
  reason: string;
  names: string[];
  timeoutSeconds?: number;
}

/** Validate every argument before any core call; errors start with "invalid input: ". */
function validateParams(kind: NodToolKind, params: unknown): ValidatedParams {
  const p = (params ?? {}) as Record<string, unknown>;
  const command = p.command;
  if (typeof command !== "string" || command.trim() === "") {
    throw new Error("invalid input: command must be a non-empty string");
  }
  const badReason = reasonError(p.reason);
  if (badReason) throw new Error(badReason);

  let timeoutSeconds: number | undefined;
  if (p.timeout_seconds !== undefined) {
    const t = p.timeout_seconds;
    if (typeof t !== "number" || !Number.isFinite(t) || t < 1) {
      throw new Error("invalid input: timeout_seconds must be at least 1 second");
    }
    timeoutSeconds = Math.floor(t); // the core decodes an integer
  }

  let names: string[] = [];
  if (kind === "secrets") {
    const raw = p.secrets;
    if (!Array.isArray(raw) || raw.length < 1) {
      throw new Error("invalid input: secrets must be a non-empty array of names");
    }
    for (const name of raw) {
      if (typeof name !== "string" || name.trim() === "") {
        throw new Error("invalid input: each secret name must be a non-empty string");
      }
    }
    names = raw as string[];
  }

  // Fail closed: a command that could render differently than it runs, or a
  // hostile name, never reaches the core window.
  const unsafeChar = findUnsafeCommandChar(command);
  if (unsafeChar !== null) throw new Error(unsafeChar);
  const unsafeLayout = findUnsafeCommandLayout(command);
  if (unsafeLayout !== null) throw new Error(unsafeLayout);
  const invalidNames = validateSecretNames(names);
  if (invalidNames !== null) throw new Error(invalidNames);

  return { command, reason: p.reason as string, names, timeoutSeconds };
}

/* eslint-disable @typescript-eslint/no-explicit-any */
export function createExecute(kind: NodToolKind, core?: NodCoreDeps) {
  return async (_toolCallId: unknown, params: unknown, signal: AbortSignal | undefined, _onUpdate: unknown, ctx: any) => {
    // No interactive UI (print/json modes, subagents): refuse.
    if (!modeAllowsTool(ctx.hasUI, ctx.mode)) {
      throw new Error(NO_UI_MESSAGE);
    }

    const { command, reason, names, timeoutSeconds } = validateParams(kind, params);

    // Fail closed: an already-aborted call never spawns anything.
    if (signal?.aborted) throw new Error(ABORTED_MESSAGE);

    const findCoreFn = core?.findCore ?? findCore;
    const execFn = core?.runExec ?? runExec;
    const { bin } = await findCoreFn();

    const cwd = typeof ctx.cwd === "string" && ctx.cwd !== "" ? ctx.cwd : process.cwd();
    const request = buildRequest({
      command,
      reason,
      cwd: isAbsolute(cwd) ? cwd : resolve(cwd),
      secretNames: names,
      sudo: kind === "sudo",
      timeoutSeconds,
    });

    let resp: CoreResponse;
    try {
      resp = await execFn(bin, request, signal);
    } catch (err) {
      // The command may already have started: it may have had partial effects.
      if (signal?.aborted) throw new Error(CANCELLED_MESSAGE);
      throw err;
    }

    const problem = responseProblem(resp);
    if (problem) throw new Error(problem);
    return { content: [{ type: "text", text: formatResult(resp) }], details: {} };
  };
}
/* eslint-enable @typescript-eslint/no-explicit-any */
