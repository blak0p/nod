// RPC-mode handler for nod_run (pi-rpc-mode S2/S3/S5): the same approval flow
// as the Claude Code mod — screen the command, ask through ctx.ui.select with
// Deny first, and only on the exact "Run" locate the core and exec. The
// request carries secret NAMES and flags only (collect_secrets /
// collect_sudo_password): the core collects the values itself in the native
// masked dialog, so they never transit Pi (ctx.ui.input is not masked). Pure
// module: the Pi UI and the core calls are injected, so node --test runs it
// directly; src/index.ts only wires the real ones.

import { findCore, type CoreResponse } from "./core.ts";
import { buildRequest, formatResult, runExecRedacted } from "./request.ts";
import {
  buildRpcApprovalTitle,
  isApproved,
  DENIED_MESSAGE,
  RPC_APPROVAL_OPTIONS,
} from "./rpc-approval.ts";
import { findUnsafeCommandChar, findUnsafeCommandLayout, validateSecretNames } from "./safety.ts";

/** Parity with the TUI path: an abort while the command runs. */
export const CANCELLED_MESSAGE =
  "Cancelled: the command was stopped while running and may have partially run.";

/** The slice of ctx.ui this handler uses (the real Pi UI or a test fake). */
export interface RpcUi {
  select(
    title: string,
    options: string[],
    opts?: { signal?: AbortSignal },
  ): Promise<string | undefined>;
}

export interface RpcHandleInput {
  command: string;
  cwd?: string;
  /** Secret env-var NAMES (never values). */
  secretNames: string[];
  sudo: boolean;
  timeoutSeconds?: number;
  /** The tool call's abort signal; aborting the dialog denies, aborting mid-run cancels. */
  signal?: AbortSignal;
  ui: RpcUi;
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
 * Race the approval dialog against the tool's abort signal (advisory A1): a
 * host whose `ui.select` ignores the signal and never settles must not hang
 * the tool call. On abort the race rejects (handleRpc turns that into the
 * exact deny and spawns nothing); the select promise's later outcome is
 * swallowed so it can never become an unhandled rejection.
 */
function selectWithAbort(
  ui: RpcUi,
  title: string,
  options: string[],
  signal?: AbortSignal,
): Promise<string | undefined> {
  // S10: an already-aborted call never opens the dialog.
  if (signal?.aborted) return Promise.reject(new Error(DENIED_MESSAGE));
  const selectPromise = ui.select(title, options, signal ? { signal } : undefined);
  if (!signal) return selectPromise;
  return new Promise((resolve, reject) => {
    const onAbort = () => {
      selectPromise.catch(() => {});
      reject(new Error(DENIED_MESSAGE));
    };
    if (signal.aborted) {
      onAbort();
      return;
    }
    signal.addEventListener("abort", onAbort, { once: true });
    selectPromise.then(
      (value) => {
        signal.removeEventListener("abort", onAbort);
        resolve(value);
      },
      () => {
        signal.removeEventListener("abort", onAbort);
        reject(new Error("approval dialog failed"));
      },
    );
  });
}

/**
 * Handle one nod_run call in RPC mode. Order: screen the command and the
 * secret NAMES (unsafe characters/layout/names are rejected BEFORE the
 * dialog, nothing spawned), ask (Deny first; anything but an exact "Run" —
 * including dismiss, timeout, a thrown dialog error and an abort — denies
 * with the exact message and spawns nothing, not even the core version
 * probe), then locate the core, then exec with NAMES/flags only. Returns the
 * formatted tool text; throws on deny, bad input, abort or core failure.
 */
export async function handleRpc(
  input: RpcHandleInput,
  deps: RpcDeps = {},
): Promise<string> {
  const { command, cwd, secretNames, sudo, timeoutSeconds, signal, ui } = input;

  // S5: fail closed BEFORE asking — the dialog never opens for a command that
  // could render differently than it runs. Nothing is spawned here either.
  const unsafeChar = findUnsafeCommandChar(command);
  if (unsafeChar !== null) throw new Error(unsafeChar);
  const unsafeLayout = findUnsafeCommandLayout(command);
  if (unsafeLayout !== null) throw new Error(unsafeLayout);
  // A2: validate the secret NAMES before the dialog — a hostile name (newlines,
  // end-marker text, ...) must never render into the title. The error names the
  // rule, never the raw name.
  const invalidNames = validateSecretNames(secretNames);
  if (invalidNames !== null) throw new Error(invalidNames);

  // S2: approval through ctx.ui.select; Deny is the first option. The tool
  // signal dismisses the dialog programmatically (it resolves undefined → deny)
  // and is raced against it, so a host that ignores the signal cannot hang us.
  const title = buildRpcApprovalTitle({ command, cwd, secretNames, sudo });
  let answer: string | undefined;
  try {
    answer = await selectWithAbort(ui, title, [...RPC_APPROVAL_OPTIONS], signal);
  } catch {
    answer = undefined; // dismiss/reject/timeout/abort: deny (S2, A1)
  }
  // Fail closed: an aborted tool call never proceeds, even if an answer came back.
  if (signal?.aborted) throw new Error(DENIED_MESSAGE);
  if (!isApproved(answer)) throw new Error(DENIED_MESSAGE);

  // Only after an explicit Run: locate the core (a deny spawns nothing, so
  // this is also where the first spawn happens).
  const findCoreFn = deps.findCore ?? findCore;
  const execFn = deps.runExecRedacted ?? runExecRedacted;
  const { bin } = await findCoreFn();

  // S3: NAMES and flags only — the core collects the values in the native
  // masked dialog, so no secret value ever transits Pi or the request.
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