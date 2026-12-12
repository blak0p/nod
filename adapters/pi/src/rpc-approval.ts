// The denial message shared by the Pi TUI modal path. RPC mode has no Pi-side
// approval — the core's native window is the only Run/Deny — so this module
// holds just that message. Pure module: importing it yields exactly this one
// runtime export.

/** The exact denial message required by the spec. */
export const DENIED_MESSAGE = "Denied by the user: the command was not run.";
