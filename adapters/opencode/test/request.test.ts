// S6 tests: the protocol v1 request is NAMES/flags only (S3) and the core
// response is passed through as ok / exit_code / redacted output (S1).

import { test } from "node:test";
import assert from "node:assert/strict";
import { buildRequest, formatResult } from "../nod/src/request.js";

test("buildRequest: out-of-band request carries collect_secrets/collect_sudo_password only", () => {
  const req = buildRequest({
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    secretNames: ["API_TOKEN"],
    sudo: true,
    timeoutSeconds: 42,
  });
  assert.deepEqual(req, {
    version: 1,
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    collect_secrets: ["API_TOKEN"],
    collect_sudo_password: true,
    timeout_seconds: 42,
  });
  // No value-bearing fields ever exist in an adapter request.
  assert.ok(!("secrets" in req));
  assert.ok(!("sudo_password" in req));
});

test("buildRequest: empty secret/sudo fields are omitted", () => {
  assert.deepEqual(buildRequest({ command: "echo hi" }), { version: 1, command: "echo hi" });
});

test("buildRequest: cwd is sent when a directory source exists, omitted otherwise", () => {
  assert.equal(buildRequest({ command: "echo hi", cwd: "/srv/proj" }).cwd, "/srv/proj");
  assert.ok(!("cwd" in buildRequest({ command: "echo hi" })));
});

test("formatResult: the core's redacted output, exit code and ok flag pass through", () => {
  assert.equal(
    formatResult({ version: 1, ok: true, exit_code: 0, output: "hi\n" }),
    "ok (exit 0)\nhi",
  );
  assert.equal(
    formatResult({ version: 1, ok: false, exit_code: 3, output: "boom" }),
    "failed (exit 3)\nboom",
  );
  assert.equal(
    formatResult({ version: 1, ok: false, exit_code: -1, output: "", error: "timed out" }),
    "error: timed out",
  );
  assert.equal(
    formatResult({ version: 1, ok: true, exit_code: 0, output: "tail", truncated: true }),
    "ok (exit 0)\ntail\n(output truncated)",
  );
});