// Request building and result formatting for the nod core protocol v1.
// Pure module: no imports from @earendil-works/* or typebox, so node --test
// can run it directly.

import { runExec } from "./core.ts";
import type { CoreResponse } from "./core.ts";

export interface BuildRequestInput {
  command: string;
  cwd?: string;
  /** Secret values keyed by env-var name; injected by the core, never seen by the agent. */
  secrets?: Record<string, string>;
  sudoPassword?: string;
  /**
   * Secret env-var NAMES the core collects itself through the configured
   * prompt program (protocol v1 `collect_secrets`); used by the RPC mode,
   * where the values must never transit Pi (pi-rpc-mode S3).
   */
  collectSecrets?: string[];
  /** The core collects the sudo password through the prompt program (`collect_sudo_password`). */
  collectSudoPassword?: boolean;
  timeoutSeconds?: number;
}

/** Build the protocol v1 request, omitting empty optional fields. */
export function buildRequest(input: BuildRequestInput): Record<string, unknown> {
  const request: Record<string, unknown> = {
    version: 1,
    command: input.command,
  };
  if (input.cwd) request.cwd = input.cwd;
  if (input.secrets && Object.keys(input.secrets).length > 0) {
    request.secrets = input.secrets;
  }
  if (input.sudoPassword) request.sudo_password = input.sudoPassword;
  if (input.collectSecrets && input.collectSecrets.length > 0) {
    request.collect_secrets = [...input.collectSecrets];
  }
  if (input.collectSudoPassword) request.collect_sudo_password = true;
  if (input.timeoutSeconds) request.timeout_seconds = input.timeoutSeconds;
  return request;
}

/** Replace every secret value with [REDACTED] (defense in depth; the core already redacts). */
export function redact(text: string, secretValues: string[]): string {
  let out = text;
  for (const value of secretValues) {
    if (!value) continue;
    out = out.split(value).join("[REDACTED]");
  }
  return out;
}

/**
 * Run `nod exec` and redact every thrown error message with the secret values
 * (R1-002): after the secrets are known, no error — including the non-JSON
 * core output error, which embeds the core's stderr — may reach the agent
 * carrying a secret value.
 */
export async function runExecRedacted(
  bin: string,
  request: unknown,
  secretValues: string[],
  signal?: AbortSignal,
): Promise<CoreResponse> {
  try {
    return await runExec(bin, request, signal);
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    throw new Error(redact(message, secretValues));
  }
}

/**
 * Format the core response as tool text: first line `ok (exit 0)`,
 * `failed (exit N)` or `error: <error>`, then the output, with truncation
 * noted. Secret values are redacted again before anything is returned.
 */
export function formatResult(resp: CoreResponse, secretValues: string[]): string {
  const output = redact(resp.output ?? "", secretValues);
  const error = redact(resp.error ?? "", secretValues);
  let head: string;
  if (error) {
    head = `error: ${error}`;
  } else if (resp.ok) {
    head = `ok (exit ${resp.exit_code})`;
  } else {
    head = `failed (exit ${resp.exit_code})`;
  }
  const lines = [head];
  if (output.length > 0) {
    lines.push(output.replace(/\n+$/, ""));
  }
  if (resp.truncated) {
    lines.push("(output truncated)");
  }
  return lines.join("\n");
}
