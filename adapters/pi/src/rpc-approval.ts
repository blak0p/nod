// RPC-mode approval pieces for nod_run (pi-rpc-mode S2). Pure module: no Pi
// imports, node --test runs it directly. Approval happens through Pi's
// `ctx.ui.select(title, options)`; the title carries the approval metadata
// FIRST (so a command cannot forge them) and the exact, complete command
// after it, never truncated, with a char-count end marker so any truncation
// would be visible. Only the exact answer "Run" approves; Deny is the FIRST
// option so a bare first pick / Enter never approves.

import { endMarkerText, hasSudoToken } from "./safety.ts";

/** The exact denial message required by the spec (S2). */
export const DENIED_MESSAGE = "Denied by the user: the command was not run.";

/** Deny is FIRST so the cursor preselects it; Run needs an explicit pick. */
export const RPC_APPROVAL_OPTIONS = ["Deny", "Run"] as const;

/** The approval title header line (static metadata, rendered before the command). */
const TITLE = "nod_run approval request";

export interface RpcApprovalTitleInput {
  /** The exact, complete command — shown verbatim, never truncated. */
  command: string;
  cwd?: string;
  secretNames: string[];
  sudo: boolean;
}

/**
 * Build the ctx.ui.select title: static approval metadata FIRST (cwd, secret
 * NAMES, sudo flag — never values), then the exact full command, then the
 * end-of-command marker. A `sudo` token in the command while the sudo flag is
 * false adds a visible warning (parity with the Claude Code adapter's
 * R1-002, warning only).
 */
export function buildRpcApprovalTitle(input: RpcApprovalTitleInput): string {
  const lines = [TITLE, ""];
  lines.push(`cwd: ${input.cwd ?? "unknown"}`);
  lines.push(`secrets: ${input.secretNames.length > 0 ? input.secretNames.join(", ") : "none"}`);
  lines.push("(values are typed into a native dialog by the nod core, never here)");
  lines.push(`sudo: ${input.sudo ? "yes" : "no"}`);
  if (!input.sudo && hasSudoToken(input.command)) {
    lines.push(
      "WARNING: the command contains the token 'sudo' but the sudo flag is false —",
      "check whether sudo is actually needed before approving.",
    );
  }
  lines.push("", input.command, "", endMarkerText(input.command));
  return lines.join("\n");
}

/** Only an exact "Run" approves; anything else (dismiss, reject, free text) denies. */
export function isApproved(answer: unknown): boolean {
  return answer === "Run";
}