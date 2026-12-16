// Mode gate for the nod tools. Pure module: no Pi imports. The tools run only
// in an interactive context: the TUI and RPC mode (Gentle Shell Desktop). In
// both, the approval is nod's own core window; Pi draws nothing. Print/JSON
// modes and contexts without UI (subagents) refuse — fail closed on unknown
// modes.

export function modeAllowsTool(hasUI: boolean, mode: string): boolean {
  return hasUI && (mode === "tui" || mode === "rpc");
}
