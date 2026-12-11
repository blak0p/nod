// Request building and result formatting for the nod core protocol v1.
// Out-of-band posture (S3, like the Claude Code adapter): the adapter never
// sees secret values, so the request carries NAMES and flags only
// (collect_secrets / collect_sudo_password) and never a `secrets` map or
// `sudo_password`. Pure module: no @opencode/plugin import, node --test safe.

/** The protocol version this adapter speaks (protocol v1). */
export const PROTOCOL_VERSION = 1;

/**
 * Build the protocol v1 request: secret NAMES and flags only. It never
 * carries a `secrets` map or `sudo_password` — the core collects the values
 * itself through its native masked dialog (S3).
 */
export function buildRequest({ command, secretNames = [], sudo = false, timeoutSeconds, cwd }) {
  const request = { version: PROTOCOL_VERSION, command };
  if (secretNames.length > 0) request.collect_secrets = [...secretNames];
  if (sudo) request.collect_sudo_password = true;
  if (timeoutSeconds !== undefined) request.timeout_seconds = timeoutSeconds;
  // The session's folder: what the form showed is what runs. Omitted when no
  // directory source exists (never the server's own process.cwd()).
  if (cwd) request.cwd = cwd;
  return request;
}

/**
 * Format the core response as tool text: first line `ok (exit N)`,
 * `failed (exit N)` or `error: <error>`, then the output, with truncation
 * noted. The core's output is already redacted; the adapter holds no secret
 * values to redact with (S3), so this is a pure pass-through of the
 * redacted output, exit code and ok flag (S1).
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