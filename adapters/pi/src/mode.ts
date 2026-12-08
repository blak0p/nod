// Mode gate for nod_run (pi-rpc-mode S1/S4). Pure module: no Pi imports.
// The tool runs only in an interactive context: the TUI (centered overlay
// modal, unchanged) and RPC mode (ctx.ui.select approval, used by Gentle
// Shell Desktop). Print/JSON modes and contexts without UI (subagents) have
// no way to ask for approval, so they refuse — fail closed on unknown modes.

export function modeAllowsTool(hasUI: boolean, mode: string): boolean {
  return hasUI && (mode === "tui" || mode === "rpc");
}