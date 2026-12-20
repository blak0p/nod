// Request building and result formatting for protocol v2. The adapter never
// sees secret values: the request carries NAMES and flags only, and the core
// collects every value itself in its own window. Pure module: no imports from
// @earendil-works/* or typebox, so node --test can run it directly.

import { readFileSync } from "node:fs";
import { PROTOCOL_VERSION } from "./core.ts";
import type { CoreResponse } from "./core.ts";

export const ADAPTER_NAME = "pi";
export const MAX_REASON_CHARS = 200;

/** This package's own version, read from its package.json. */
export const ADAPTER_VERSION: string = JSON.parse(
  readFileSync(new URL("../package.json", import.meta.url), "utf8"),
).version;

export interface BuildRequestInput {
  command: string;
  reason: string;
  /** Absolute working directory. */
  cwd: string;
  /** Env-var NAMES only (never values). */
  secretNames?: string[];
  sudo?: boolean;
  timeoutSeconds?: number;
}

/** Build the protocol v2 request, omitting empty optional fields. */
export function buildRequest(input: BuildRequestInput): Record<string, unknown> {
  const request: Record<string, unknown> = {
    version: PROTOCOL_VERSION,
    adapter: { name: ADAPTER_NAME, version: ADAPTER_VERSION },
    reason: input.reason,
    command: input.command,
    cwd: input.cwd,
  };
  if (input.secretNames && input.secretNames.length > 0) request.secrets = [...input.secretNames];
  if (input.sudo) request.sudo = true;
  if (input.timeoutSeconds !== undefined) request.timeout_seconds = input.timeoutSeconds;
  return request;
}

/** The reason problem for a tool argument, or null when it is valid. */
export function reasonError(reason: unknown): string | null {
  const hint = `write, in one line of at most ${MAX_REASON_CHARS} characters, why you run this command`;
  if (typeof reason !== "string" || reason.trim() === "") return `invalid input: reason is required: ${hint}`;
  if (/\p{Cc}/u.test(reason)) return `invalid input: reason must be one line without control characters: ${hint}`;
  if ([...reason].length > MAX_REASON_CHARS) return `invalid input: reason is over ${MAX_REASON_CHARS} characters: ${hint}`;
  return null;
}

function coreHint(): string {
  return (
    "Update the core with `nod update`, or this adapter by re-running " +
    `\`nod setup --agents ${ADAPTER_NAME}\` (it pins the latest @blak0p/nod-pi package), whichever is older.`
  );
}

/** What the command produced before the timeout: exit code, output, truncation. */
function timeoutDetail(resp: CoreResponse): string {
  const output = typeof resp.output === "string" ? resp.output.replace(/\n+$/, "") : "";
  if (output.length === 0) return "";
  let out = "";
  if (typeof resp.exit_code === "number") out += ` (exit ${resp.exit_code})`;
  out += `\n${output}`;
  if (resp.truncated) out += "\n(output truncated)";
  return out;
}

/**
 * A refusal message when the response must not be taken at face value: a
 * version other than the adapter's, or one of the named error codes. Null when
 * the response is an ordinary result.
 */
export function responseProblem(resp: CoreResponse): string | null {
  if (resp.version !== PROTOCOL_VERSION) {
    const v = resp.version;
    const which =
      typeof v === "number" && v < PROTOCOL_VERSION
        ? "Update the core with `nod update`."
        : typeof v === "number" && v > PROTOCOL_VERSION
          ? `Update this adapter by re-running \`nod setup --agents ${ADAPTER_NAME}\` (it pins the latest @blak0p/nod-pi package).`
          : coreHint();
    return `protocol mismatch: the core answered with protocol ${v}, this adapter speaks protocol ${PROTOCOL_VERSION}. ${which}`;
  }
  const error = typeof resp.error === "string" ? resp.error : "";
  switch (resp.error_code) {
    case "version_mismatch":
      if (error) return error.startsWith("protocol mismatch:") ? error : `protocol mismatch: ${error}`;
      return `protocol mismatch: the core refused this adapter's protocol version. ${coreHint()}`;
    case "missing_reason":
      return `refused, nothing ran: ${error || "the reason is missing or invalid"}. Call again with a one-line reason of at most ${MAX_REASON_CHARS} characters saying why you run this command.`;
    case "denied":
      return `denied: the user denied the command in nod's window; nothing ran.${error ? ` (${error})` : ""}`;
    case "window_unavailable":
      return `nod's approval window could not open, nothing ran: ${error || "no window available"}`;
    case "timeout":
      return `timeout: ${error || "the approval window or the command ran out of time"}${timeoutDetail(resp)}`;
    default:
      return null;
  }
}

/** The core's redacted output, exit code and ok flag as text. */
export function formatResult(resp: CoreResponse): string {
  const output = typeof resp.output === "string" ? resp.output : "";
  const error = typeof resp.error === "string" ? resp.error : "";
  const head = error ? `error: ${error}` : resp.ok ? `ok (exit ${resp.exit_code})` : `failed (exit ${resp.exit_code})`;
  const lines = [head];
  if (output.length > 0) lines.push(output.replace(/\n+$/, ""));
  if (resp.truncated) lines.push("(output truncated)");
  return lines.join("\n");
}
