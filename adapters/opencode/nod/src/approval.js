// Approval through OpenCode's own permission prompt (S2, user decisions L2
// «Ask every time» and L9 «Aviso de permisos de OpenCode»): before anything
// runs, execute calls ctx.permission.assert with action `nod_run`, the exact
// full command as the only resource, metadata { required: true, secrets:
// NAMES, sudo, cwd } and NO `save` — so "always" never persists a rule
// (L4.4) and `metadata.required` stops `opencode run --auto` from
// auto-approving (L4.2). Every call asks; nothing is remembered between
// calls.
//
// S4 / abort: the v2.5.0 core does NOT settle a pending permission request
// when the tool's fiber is interrupted — the wait is interrupted but the
// request is only forgotten from the pending map (packages/core/src/
// permission.ts: `restore(Deferred.await(...))` + `Effect.ensuring(pending
// .delete)`; the deferred is never failed and no `permission.replied` event
// is published). The plugin-side assert promise is also NOT tied to
// context.signal (packages/plugin/src/promise/adapter.ts runs it on the
// plugin runtime). So the wait is raced against context.signal here: on
// abort nothing runs, and the lingering pending request is rejected
// best-effort (list + reply reject) so the prompt disappears and nobody can
// approve it later.
//
// Permission errors (decline, rejection with feedback, any error) PROPAGATE
// as-is — S2: they are never returned as tool output.
//
// Pure module: no @opencode/plugin import, node --test safe.

/** Exact messages required by the spec (S4). */
export const CANCELLED_WHILE_WAITING_MESSAGE =
  "Cancelled: the approval wait was stopped before an answer; the command was not run.";
export const CANCELLED_WHILE_RUNNING_MESSAGE =
  "Cancelled: the command was stopped while running and may have partially run.";
export const CANCELLED_NOTHING_RAN_MESSAGE =
  "Cancelled: the session was stopped after the approval but before the command started; nothing was run.";

class ApprovalAbortError extends Error {
  constructor() {
    // S4: abort while the prompt is pending — the user stopped the session
    // before an answer; the exact message the tool reports.
    super(CANCELLED_WHILE_WAITING_MESSAGE);
    this.name = "ApprovalAbortError";
  }
}

/**
 * Ask OpenCode's permission prompt for this exact call and wait for the
 * answer, racing `signal`.
 *
 * Resolves only when the assert resolves (explicit approval: once/always).
 * Rejects with the assert's own error when the user declines (TUI reject/
 * dismiss → DeclinedError, `opencode run` auto-reject → CorrectedError) or
 * when anything else fails — the error propagates, it is never tool output
 * (S2). Throws the waiting-cancellation when `signal` aborts while the
 * prompt is pending (the lingering request is rejected best-effort first).
 * Throws the waiting-cancellation before asserting when the signal is
 * already aborted.
 */
export async function approveViaPermission({
  ctx,
  sessionID,
  agent,
  messageID,
  callID,
  command,
  secretNames = [],
  sudo = false,
  cwd,
  signal,
}) {
  // Already cancelled before the prompt existed: nothing asked, nothing runs.
  if (signal?.aborted) {
    throw new ApprovalAbortError();
  }

  const input = {
    sessionID,
    agent,
    source: { type: "tool", messageID, id: callID },
    action: "nod_run",
    // The exact, complete command is the only resource (S2).
    resources: [command],
    // Names only — never values (S3). `required` stops `opencode run --auto`
    // from auto-approving; NO `save`: "always" never persists a rule (L4.4).
    metadata: {
      required: true,
      secrets: [...secretNames],
      sudo: sudo === true,
      cwd: cwd ?? null,
    },
  };

  const assertPromise = Promise.resolve().then(() => ctx.permission.assert(input));
  // If this side loses the race (abort wins), a later rejection of the assert
  // must not become an unhandled rejection.
  assertPromise.catch(() => {});

  if (!signal) {
    await assertPromise;
    return;
  }

  let onAbort;
  const aborted = new Promise((_resolve, reject) => {
    onAbort = () => reject(new ApprovalAbortError());
    signal.addEventListener("abort", onAbort, { once: true });
  });

  let failure;
  try {
    await Promise.race([assertPromise, aborted]);
  } catch (err) {
    failure = err;
  } finally {
    signal.removeEventListener("abort", onAbort);
  }

  if (failure) {
    if (failure instanceof ApprovalAbortError) {
      // S4: abort while the prompt is pending — reject the lingering request
      // best-effort (the core does not settle it on tool abort), then report
      // the cancellation. Nothing runs, now or later.
      await rejectPendingQuietly(ctx, { sessionID, messageID, callID });
    }
    // Declines and permission errors propagate as-is (S2).
    throw failure;
  }
}

/**
 * Best-effort: reject this call's still-pending permission request(s) so the
 * TUI prompt disappears and no late approval can matter. A failing list or
 * reply must never mask the cancellation.
 */
async function rejectPendingQuietly(ctx, { sessionID, messageID, callID }) {
  try {
    const listed = await ctx.permission.list({ sessionID });
    const requests = Array.isArray(listed) ? listed : [];
    for (const request of requests) {
      if (!request || request.action !== "nod_run") continue;
      // Only this call's own request(s); never touch other sessions or asks.
      if (request.source?.messageID !== messageID || request.source?.id !== callID) {
        continue;
      }
      try {
        await ctx.permission.reply({ sessionID, requestID: request.id, decision: "reject" });
      } catch {
        // Already settled or gone: nothing else to do.
      }
    }
  } catch {
    // Cleanup is best effort; the cancellation still stands.
  }
}
/**
 * The evaluate hook (S2/L2 «Ask every time», NOTES (d)): force `ask` for every
 * `nod_run` call, whatever the configured rules, saved rules or evaluation
 * defaults say. Without it, an OpenCode v2.5.0 environment whose evaluation
 * resolves unknown actions to `allow` (observed live, 2026-12-09: assert
 * resolved in ~1 ms with no pending request) would run the command with no
 * prompt at all. The hook runs after saved rules merge (permission.ts:256-279),
 * so forcing `ask` here also defeats a saved "always".
 */
export function registerAlwaysAskHook(ctx) {
  ctx.permission.hook("evaluate", (event) => {
    if (event.action === "nod_run") event.effect = "ask";
  });
}
