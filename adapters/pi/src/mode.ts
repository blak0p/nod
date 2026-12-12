// Mode gate for the nod tools (pi-rpc-mode S1/S4). Pure module: no Pi imports.
// The tools run only in an interactive context: the TUI (nod's native window
// plus Pi's centered overlay modal for the values) and RPC mode (nod's native
// window, used by Gentle Shell Desktop). Print/JSON modes and contexts without
// UI (subagents) have no way to ask for approval, so they refuse — fail closed
// on unknown modes.

export function modeAllowsTool(hasUI: boolean, mode: string): boolean {
  return hasUI && (mode === "tui" || mode === "rpc");
}