import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import {
  ADAPTER_NAME,
  ADAPTER_VERSION,
  MAX_REASON_CHARS,
  buildRequest,
  formatResult,
  reasonError,
  responseProblem,
} from "../src/request.ts";

const pkg = JSON.parse(readFileSync(new URL("../package.json", import.meta.url), "utf8"));

test("adapter identity: name pi, version from package.json", () => {
  assert.equal(ADAPTER_NAME, "pi");
  assert.equal(typeof pkg.version, "string");
  assert.equal(ADAPTER_VERSION, pkg.version);
});

test("buildRequest: protocol v2 shape with names only", () => {
  const req = buildRequest({
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    reason: "call the API",
    cwd: "/tmp/proj",
    secretNames: ["API_TOKEN"],
    sudo: true,
    timeoutSeconds: 42,
  });
  assert.deepEqual(req, {
    version: 2,
    adapter: { name: "pi", version: pkg.version },
    reason: "call the API",
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    cwd: "/tmp/proj",
    secrets: ["API_TOKEN"],
    sudo: true,
    timeout_seconds: 42,
  });
});

test("buildRequest: omits empty optional fields and carries no v1 value fields", () => {
  const req = buildRequest({ command: "echo hi", reason: "r", cwd: "/w" });
  assert.deepEqual(req, {
    version: 2,
    adapter: { name: "pi", version: pkg.version },
    reason: "r",
    command: "echo hi",
    cwd: "/w",
  });
  for (const k of ["collect_secrets", "collect_sudo_password", "sudo_password"]) assert.ok(!(k in req));
});

test("reasonError: accepts a one-line reason up to 200 code points", () => {
  assert.equal(reasonError("install the package"), null);
  assert.equal(reasonError("a".repeat(MAX_REASON_CHARS)), null);
  assert.equal(reasonError("😀".repeat(MAX_REASON_CHARS)), null); // code points, not UTF-16 units
});

test("reasonError: refuses missing, empty, blank, non-string, long and control-character reasons", () => {
  assert.match(reasonError(undefined)!, /^invalid input: reason is required: /);
  assert.match(reasonError("")!, /^invalid input: reason is required: /);
  assert.match(reasonError("   ")!, /^invalid input: reason is required: /);
  assert.match(reasonError(5)!, /^invalid input: reason is required: /);
  assert.match(reasonError("a".repeat(201))!, /^invalid input: reason is over 200 characters: /);
  assert.match(reasonError("two\nlines")!, /^invalid input: reason must be one line without control characters: /);
  assert.match(reasonError("tab\there")!, /control characters/);
  assert.match(reasonError("esc\x1b[0m")!, /control characters/);
});

const ok = { version: 2, ok: true, exit_code: 0, output: "hi\n", truncated: false, error: "" };

test("responseProblem: an ordinary result is not a problem", () => {
  assert.equal(responseProblem(ok), null);
  assert.equal(responseProblem({ ...ok, ok: false, exit_code: 3, error_code: "" } as any), null);
});

test("responseProblem: a response of another protocol version names what to update", () => {
  assert.match(responseProblem({ ...ok, version: 1 })!, /^protocol mismatch: .*protocol 1.*protocol 2\. Update the core with `nod update`\./);
  assert.match(responseProblem({ ...ok, version: 3 })!, /Update this adapter by re-running `nod setup --agents pi`/);
});

test("responseProblem: version_mismatch passes the core text with the mismatch prefix", () => {
  const p = responseProblem({ ...ok, ok: false, exit_code: -1, error_code: "version_mismatch", error: "the core is older, run `nod update`" } as any)!;
  assert.equal(p, "protocol mismatch: the core is older, run `nod update`");
  const q = responseProblem({ ...ok, ok: false, error_code: "version_mismatch", error: "protocol mismatch: x" } as any)!;
  assert.equal(q, "protocol mismatch: x");
  assert.match(responseProblem({ ...ok, ok: false, error_code: "version_mismatch" } as any)!, /nod update.*nod setup --agents pi/s);
});

test("responseProblem: missing_reason, denied, window_unavailable", () => {
  assert.match(
    responseProblem({ ...ok, ok: false, error_code: "missing_reason", error: "reason is empty" } as any)!,
    /^refused, nothing ran: reason is empty\. Call again with a one-line reason of at most 200 characters/,
  );
  assert.equal(
    responseProblem({ ...ok, ok: false, error_code: "denied", error: "" } as any),
    "denied: the user denied the command in nod's window; nothing ran.",
  );
  assert.equal(
    responseProblem({ ...ok, ok: false, error_code: "window_unavailable", error: "no webkit" } as any),
    "nod's approval window could not open, nothing ran: no webkit",
  );
});

test("responseProblem: timeout keeps the output and the exit code", () => {
  const p = responseProblem({ ...ok, ok: false, exit_code: 124, output: "partial\n", truncated: true, error_code: "timeout", error: "timed out" } as any)!;
  assert.equal(p, "timeout: timed out (exit 124)\npartial\n(output truncated)");
  assert.equal(responseProblem({ ...ok, ok: false, exit_code: -1, output: "", error_code: "timeout", error: "t" } as any), "timeout: t");
});

test("formatResult: ok, failed, error, truncated", () => {
  assert.equal(formatResult(ok), "ok (exit 0)\nhi");
  assert.equal(formatResult({ ...ok, output: "" }), "ok (exit 0)");
  assert.equal(formatResult({ ...ok, ok: false, exit_code: 3, output: "boom\n" }), "failed (exit 3)\nboom");
  assert.equal(formatResult({ ...ok, ok: false, exit_code: -1, output: "", error: "bad" }), "error: bad");
  assert.equal(formatResult({ ...ok, output: "tail", truncated: true }), "ok (exit 0)\ntail\n(output truncated)");
});

test("the adapter has no redaction left: output is passed through as the core redacted it", async () => {
  const mod = await import("../src/request.ts");
  assert.ok(!("redact" in mod));
  assert.ok(!("runExecRedacted" in mod));
  assert.equal(formatResult({ ...ok, output: "[REDACTED:API_TOKEN] seen\n" }), "ok (exit 0)\n[REDACTED:API_TOKEN] seen");
});
