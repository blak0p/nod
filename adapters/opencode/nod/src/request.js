// Request building and result formatting for the nod core protocol v2.
// Out-of-band posture (like the other adapters): the adapter never sees secret
// values, so the request carries secret NAMES and a sudo flag only; the core
// collects every value itself. Pure module: no @opencode/plugin import,
// node --test safe.

import { ADAPTER_NAME, ADAPTER_VERSION } from "./version.js";

/** The protocol version this adapter speaks (protocol v2, no v1 compatibility). */
export const PROTOCOL_VERSION = 2;

export const MAX_REASON_CHARS = 200;

const UPDATE_ADAPTER =
  "update this plugin through OpenCode's plugin channel (`opencode plugin add nod-opencode@<version>`, or re-run `nod setup --agents opencode`)";

/**
 * Build the protocol v2 request: version, adapter {name, version}, reason,
 * command, absolute cwd, secret NAMES, sudo flag and timeout. It never
 * carries a value.
 */
export function buildRequest({ command, reason, cwd, secretNames = [], sudo = false, timeoutSeconds }) {
  const request = {
    version: PROTOCOL_VERSION,
    adapter: { name: ADAPTER_NAME, version: ADAPTER_VERSION },
    reason,
    command,
    cwd,
  };
  if (secretNames.length > 0) request.secrets = [...secretNames];
  if (sudo) request.sudo = true;
  if (timeoutSeconds !== undefined) request.timeout_seconds = timeoutSeconds;
  return request;
}

/** The reason problem for a tool argument, or null when it is valid. */
export function reasonError(reason) {
  const hint = `write, in one line of at most ${MAX_REASON_CHARS} characters, why you run this command`;
  if (typeof reason !== "string" || reason.trim() === "") return `invalid input: reason is required: ${hint}`;
  if (/\p{Cc}/u.test(reason)) return `invalid input: reason must be one line without control characters: ${hint}`;
  if ([...reason].length > MAX_REASON_CHARS) return `invalid input: reason is over ${MAX_REASON_CHARS} characters: ${hint}`;
  return null;
}

/** What the command produced before the timeout: exit code, redacted output, truncation. */
function timeoutDetail(resp) {
  const output = typeof resp.output === "string" ? resp.output.replace(/\n+$/, "") : "";
  const parts = [];
  if (typeof resp.exit_code === "number" && output.length > 0) parts.push(` (exit ${resp.exit_code})`);
  if (output.length > 0) parts.push(`\n${output}`);
  if (output.length > 0 && resp.truncated) parts.push("\n(output truncated)");
  return parts.join("");
}

/**
 * A refusal message when the response must not be taken at face value: a
 * version other than the adapter's, a `version_mismatch` from the core, or one
 * of the named error codes. Null when the response is an ordinary result.
 */
export function responseProblem(resp) {
  if (resp.version !== PROTOCOL_VERSION) {
    const v = resp.version;
    const which =
      typeof v === "number" && v < PROTOCOL_VERSION
        ? "Update the core with `nod update`."
        : typeof v === "number" && v > PROTOCOL_VERSION
          ? `Please ${UPDATE_ADAPTER}.`
          : `Update the core with \`nod update\` or ${UPDATE_ADAPTER}, whichever is older.`;
    return `protocol mismatch: the core answered with protocol ${v}, this plugin speaks protocol ${PROTOCOL_VERSION}. ${which}`;
  }
  const error = typeof resp.error === "string" ? resp.error : "";
  switch (resp.error_code) {
    case "version_mismatch":
      if (error) return error.startsWith("protocol mismatch:") ? error : `protocol mismatch: ${error}`;
      return `protocol mismatch: the core refused this plugin's protocol version. Update the core with \`nod update\` or ${UPDATE_ADAPTER}, whichever is older.`;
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

/**
 * Format the core response as tool text: first line `ok (exit N)`,
 * `failed (exit N)` or `error: <error>`, then the output, with truncation
 * noted. The core's output is already redacted; this is a pure pass-through
 * of the redacted output, exit code and ok flag.
 */
export function formatResult(resp) {
  const output = typeof resp.output === "string" ? resp.output : "";
  const error = typeof resp.error === "string" ? resp.error : "";
  let head;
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
