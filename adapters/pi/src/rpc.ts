// RPC-mode handler for the two nod tools (S1/S4/S5). There is no Pi-side
// approval at all: the request carries secret NAMES/flags only
// (collect_secrets / collect_sudo_password) and the core's native window is
// the only Run/Deny — it collects the values itself, so they never transit Pi.
// Unsafe commands and invalid secret names are rejected before anything
// spawns. Pure module: the core calls are injected, so node --test runs it
// directly; src/index.ts only wires the real ones.

import { findCore } from "./core.ts";
import { buildRequest, formatResult, runExecRedacted } from "./request.ts";
import type { CoreResponse } from "./core.ts";
import { DENIED_MESSAGE } from "./rpc-approval.ts";
import { findUnsafeCommandChar, findUnsafeCommandLayout, validateSecretNames } from "./safety.ts";

/** Parity with the TUI path: an abort while the command runs. */
export const CANCELLED_MESSAGE =
  "Cancelled: the command was stopped while running and may have partially run.";

export interface RpcHandleInput {
  command: string;
  cwd?: string;
  /** Secret env-var NAMES (never values). */
  secretNames: string[];
  sudo: boolean;
  timeoutSeconds?: number;
  /** The tool call's abort signal; aborting mid-run cancels. */
  signal?: AbortSignal;
}

/** Injectable core calls (tests); defaults are the real ones from core.ts/request.ts. */
export interface RpcDeps {
  findCore?: (env?: NodeJS.ProcessEnv) => Promise<{ bin: string; version: unknown }>;
  runExecRedacted?: (
    bin: string,
    request: unknown,
    secretValues: string[],
    signal?: AbortSignal,
  ) => Promise<CoreResponse>;
}

/**
 * Handle one nod tool call in RPC mode. Order: screen the command and the
 * secret NAMES first (unsafe characters/layout/names are rejected BEFORE
 * anything spawns, with an "invalid input: " error), then locate the core,
 * then exec with NAMES/flags only. The core's native window is the only
 * Run/Deny. Returns the formatted tool text; throws on bad input, a
 * pre-spawn abort, or core failure.
 */
export async function handleRpc(
  input: RpcHandleInput,
  deps: RpcDeps = {},
): Promise<string> {
  const { command, cwd, secretNames, sudo, timeoutSeconds, signal } = input;

  // S5: fail closed BEFORE spawning — a command that could render differently
  // than it runs never reaches the core window.
  const unsafeChar = findUnsafeCommandChar(command);
  if (unsafeChar !== null) throw new Error(unsafeChar);
  const unsafeLayout = findUnsafeCommandLayout(command);
  if (unsafeLayout !== null) throw new Error(unsafeLayout);
  // A2: validate the secret NAMES before spawning — a hostile name (newlines,
  // end-marker text, ...) must never reach the core. The error names the rule,
  // never the raw name.
  const invalidNames = validateSecretNames(secretNames);
  if (invalidNames !== null) throw new Error(invalidNames);

  // Fail closed: an already-aborted call never spawns anything.
  if (signal?.aborted) throw new Error(DENIED_MESSAGE);

  const findCoreFn = deps.findCore ?? findCore;
  const execFn = deps.runExecRedacted ?? runExecRedacted;
  const { bin } = await findCoreFn();

  // S3: NAMES and flags only — the core collects the values in the native
  // masked window, so no secret value ever transits Pi or the request.
  const request = buildRequest({
    command,
    cwd,
    collectSecrets: secretNames,
    collectSudoPassword: sudo,
    timeoutSeconds,
  });
  let resp;
  try {
    resp = await execFn(bin, request, [], signal);
  } catch (err) {
    if (signal?.aborted) {
      // The command already started: it may have had partial effects.
      throw new Error(CANCELLED_MESSAGE);
    }
    throw err; // already redacted by runExecRedacted (no-op with no values)
  }
  return formatResult(resp, []);
}
