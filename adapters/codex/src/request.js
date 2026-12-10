// Request building and result formatting for protocol v1. The adapter never
// sees secret values: the request carries NAMES and flags only (S3).

import { PROTOCOL_VERSION } from "./core.js";

export function buildRequest({ command, secretNames = [], sudo = false, timeoutSeconds }) {
  const request = { version: PROTOCOL_VERSION, command };
  if (secretNames.length > 0) request.collect_secrets = [...secretNames];
  if (sudo) request.collect_sudo_password = true;
  if (timeoutSeconds !== undefined) request.timeout_seconds = timeoutSeconds;
  return request;
}

/** Pass-through of the core's redacted output, exit code and ok flag as text. */
export function formatResult(resp) {
  const output = typeof resp.output === "string" ? resp.output : "";
  const error = typeof resp.error === "string" ? resp.error : "";
  const head = error ? `error: ${error}` : resp.ok ? `ok (exit ${resp.exit_code})` : `failed (exit ${resp.exit_code})`;
  const lines = [head];
  if (output.length > 0) lines.push(output.replace(/\n+$/, ""));
  if (resp.truncated) lines.push("(output truncated)");
  return lines.join("\n");
}
