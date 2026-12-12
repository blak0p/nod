// The cancellation messages the nod OpenCode plugin reports to the model.
//
// There is no harness-side approval here (S4): every nod tool call goes
// straight to the core, which opens nod's own native Run/Deny window — that
// window is the ONLY approval. Deny or cancel in it runs nothing. This module
// therefore holds no permission prompt helper; only the two exact messages.
//
// Pure module: no @opencode/plugin import, node --test safe.

/** Abort while the command runs: the child was terminated, it may have partially run. */
export const CANCELLED_WHILE_RUNNING_MESSAGE =
  "Cancelled: the command was stopped while running and may have partially run.";

/** Abort before anything was spawned: nothing ran. */
export const CANCELLED_NOTHING_RAN_MESSAGE =
  "Cancelled: the session was stopped before the command started; nothing was run.";
