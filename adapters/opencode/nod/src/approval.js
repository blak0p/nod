// Approval through the plugin's own OpenCode form (S2, user decisions L2/L5):
// before anything runs, execute creates a form for its own session showing the
// exact, complete command, the secret NAMES (never values), whether sudo is
// needed and the folder (cwd), with one string field whose options are Deny
// then Run and NO default, so a bare Enter picks Deny (L6.2).
//
// There is no await method for promise plugins (L6.1), so the answer is
// awaited by polling ctx.session.form.get; forms never time out, so the wait
// races context.signal (S4): on abort the pending form is cancelled and
// nothing runs. Only an answer of exactly `run` proceeds; Deny, Escape
// (cancelled), any other state or error means the command is not run.
//
// Pure module: no @opencode/plugin import, node --test safe.

/** Exact messages required by the spec (S2/S4). */
export const DENIED_MESSAGE =
  "nod_run was denied: the user did not approve the command, so nothing was run.";
export const CANCELLED_WHILE_WAITING_MESSAGE =
  "Cancelled: the approval wait was stopped before an answer; the command was not run.";
export const CANCELLED_WHILE_RUNNING_MESSAGE =
  "Cancelled: the command was stopped while running and may have partially run.";
export const CANCELLED_NOTHING_RAN_MESSAGE =
  "Cancelled: the session was stopped after the approval but before the command started; nothing was run.";
// Distinct from Deny (R3-deny-masks-errors): a broken approval channel is an
// error, not the user saying no. Still fail closed — the command is not run.
export const APPROVAL_CHANNEL_ERROR_MESSAGE =
  "nod could not read the approval form; the command was not run.";

const POLL_INTERVAL_MS = 250;
const FIELD_KEY = "decide";

class ApprovalAbortError extends Error {
  constructor() {
    // S4: abort while waiting — the user stopped the session before an
    // answer; the exact message the tool reports.
    super(CANCELLED_WHILE_WAITING_MESSAGE);
    this.name = "ApprovalAbortError";
  }
}

const defaultSleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * The rendered approval text. The v2.5.0 form TUI renders ONLY the string
 * metadata.message under the title (packages/tui/src/routes/session/form.tsx:
 * 96-99,780-785) and the field description (:884-886) — no other metadata
 * key is shown — so everything the user must see travels in this text: the
 * secret NAMES (never values), sudo, folder and the exact, complete command.
 *
 * Unforgeable layout (R1-001): the plugin-generated details come FIRST, then
 * a header stating the command's line count, then the command verbatim, then
 * an end marker. A multi-line agent-supplied command can therefore embed fake
 * detail lines only INSIDE the command block, where they cannot be mistaken
 * for the real details above.
 */
export function buildApprovalMessage({ command, secretNames = [], sudo = false, cwd }) {
  const commandLines = command.split("\n");
  const lines = [];
  lines.push(
    secretNames.length > 0
      ? `Secret names: ${secretNames.join(", ")}`
      : "Secret names: none",
  );
  lines.push(`Sudo: ${sudo === true ? "yes" : "no"}`);
  lines.push(`Folder: ${cwd ?? "(unknown)"}`);
  lines.push(
    `Command (${commandLines.length} ${commandLines.length === 1 ? "line" : "lines"}):`,
  );
  lines.push(...commandLines);
  lines.push("--- end of command ---");
  return lines.join("\n");
}

/**
 * Create the approval form and await its answer, racing `signal`.
 * Resolves "run" only for an answer of exactly `run`; "denied" for Deny or
 * Escape (cancelled); APPROVAL_CHANNEL_ERROR_MESSAGE for a get() error or
 * any other/unknown state (fail closed, but distinct from a denial —
 * R3-deny-masks-errors). Throws ApprovalAbortError-derived cancellation when
 * `signal` aborts while waiting (the pending form is cancelled first);
 * throws when create() itself fails.
 */
export async function approveViaForm({
  ctx,
  sessionID,
  command,
  secretNames = [],
  sudo = false,
  cwd,
  signal,
  sleep = defaultSleep,
}) {
  // Already cancelled before the form existed: nothing is created, nothing runs.
  if (signal?.aborted) {
    throw new ApprovalAbortError();
  }

  const form = await ctx.session.form.create({
    sessionID,
    title: "nod_run approval",
    // Names only — never values (S3). metadata.message is the ONLY rendered
    // metadata channel (L6.3 + verifier finding 1), so it carries the full
    // details; the structured keys stay for non-TUI clients.
    metadata: {
      message: buildApprovalMessage({ command, secretNames, sudo, cwd }),
      secrets: [...secretNames],
      sudo: sudo === true,
      cwd: cwd ?? null,
    },
    fields: [
      {
        key: FIELD_KEY,
        type: "string",
        title: "Run this command?",
        // Short: the full details render under the title via metadata.message.
        description: "Choose Run to execute the command above, or Deny to cancel.",
        required: true,
        // Deny first, Run second (L5); NO default, so a bare Enter picks the
        // preselected row 0 = Deny (L6.2). Closed options: the server rejects
        // answers outside them (L6).
        options: [
          { value: "deny", label: "Deny", description: "Do not run the command" },
          { value: "run", label: "Run", description: "Run the command now" },
        ],
      },
    ],
  });

  for (;;) {
    let detail;
    try {
      detail = await getForm(ctx, sessionID, form.id, signal);
    } catch (err) {
      if (err instanceof ApprovalAbortError) {
        // S4: abort while waiting — cancel the pending form, run nothing.
        await cancelQuietly(ctx, sessionID, form.id);
        throw err;
      }
      // Any other get() error: fail closed — the command is not run — but
      // report the approval-channel error, not a denial (R3-deny-masks-errors).
      // Clean up the pending form first (best effort).
      await cancelQuietly(ctx, sessionID, form.id);
      return APPROVAL_CHANNEL_ERROR_MESSAGE;
    }
    // Form.Detail is { ...info, state }; tolerate a flattened state object.
    const state = detail?.state ?? detail;
    if (state?.status === "answered") {
      const decide = state.answer?.[FIELD_KEY];
      // Only an answer of exactly `run` proceeds (S2).
      return decide === "run" ? "run" : "denied";
    }
    if (state?.status === "cancelled") {
      // Escape cancels without a message (L6.2): treat exactly like Deny.
      return "denied";
    }
    if (state?.status === "pending") {
      await sleep(POLL_INTERVAL_MS);
      continue;
    }
    // Any other state: fail closed — the command is not run — reported as an
    // approval-channel error, not a denial (R3-deny-masks-errors).
    await cancelQuietly(ctx, sessionID, form.id);
    return APPROVAL_CHANNEL_ERROR_MESSAGE;
  }
}

/** get() raced against the signal: aborts reject with ApprovalAbortError. */
function getForm(ctx, sessionID, formID, signal) {
  const pending = ctx.session.form.get({ sessionID, formID });
  if (!signal) return pending;
  if (signal.aborted) return Promise.reject(new ApprovalAbortError());
  return new Promise((resolve, reject) => {
    const onAbort = () => {
      signal.removeEventListener("abort", onAbort);
      reject(new ApprovalAbortError());
    };
    signal.addEventListener("abort", onAbort, { once: true });
    pending.then(
      (value) => {
        signal.removeEventListener("abort", onAbort);
        resolve(value);
      },
      (err) => {
        signal.removeEventListener("abort", onAbort);
        reject(err);
      },
    );
  });
}

/** Cancel a pending form; a failing cancel must not mask the cancellation. */
async function cancelQuietly(ctx, sessionID, formID) {
  try {
    await ctx.session.form.cancel({ sessionID, formID });
  } catch {
    // Already settled or gone: nothing else to do.
  }
}