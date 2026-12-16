// Tests: the protocol v2 request carries names/flags only and the core
// response is passed through as ok / exit_code / redacted output.

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { buildRequest, formatResult, responseProblem } from "../nod/src/request.js";
import { ADAPTER_VERSION } from "../nod/src/version.js";

const PKG_VERSION = JSON.parse(
  readFileSync(new URL("../package.json", import.meta.url), "utf8"),
).version;

const ADAPTER = { name: "opencode", version: PKG_VERSION };

test("buildRequest: v2 request with adapter, reason, absolute cwd, secret names and sudo", () => {
  const req = buildRequest({
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    reason: "call the API",
    cwd: "/srv/proj",
    secretNames: ["API_TOKEN"],
    sudo: true,
    timeoutSeconds: 42,
  });
  assert.deepEqual(req, {
    version: 2,
    adapter: ADAPTER,
    reason: "call the API",
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    cwd: "/srv/proj",
    secrets: ["API_TOKEN"],
    sudo: true,
    timeout_seconds: 42,
  });
  for (const gone of ["collect_secrets", "collect_sudo_password", "sudo_password"]) assert.ok(!(gone in req), gone);
});

test("buildRequest: empty secret/sudo/timeout fields are omitted", () => {
  assert.deepEqual(buildRequest({ command: "echo hi", reason: "r", cwd: "/x" }), {
    version: 2,
    adapter: ADAPTER,
    reason: "r",
    command: "echo hi",
    cwd: "/x",
  });
});

test("the adapter version constant equals package.json's version", () => {
  assert.equal(ADAPTER_VERSION, PKG_VERSION);
});

test("formatResult: the core's redacted output, exit code and ok flag pass through", () => {
  assert.equal(
    formatResult({ version: 2, ok: true, exit_code: 0, output: "hi\n" }),
    "ok (exit 0)\nhi",
  );
  assert.equal(
    formatResult({ version: 2, ok: false, exit_code: 3, output: "boom" }),
    "failed (exit 3)\nboom",
  );
  assert.equal(
    formatResult({ version: 2, ok: false, exit_code: -1, output: "", error: "timed out" }),
    "error: timed out",
  );
  assert.equal(
    formatResult({ version: 2, ok: true, exit_code: 0, output: "tail", truncated: true }),
    "ok (exit 0)\ntail\n(output truncated)",
  );
});
test("responseProblem relays the core's version_mismatch once, without the generic hint (A1)", () => {
  const p = responseProblem({ version: 2, error_code: "version_mismatch", error: "protocol mismatch: x" });
  assert.equal(p, "protocol mismatch: x");
  assert.doesNotMatch(p ?? "", /protocol mismatch: protocol mismatch/);
  assert.match(responseProblem({ version: 2, error_code: "version_mismatch" }) ?? "", /whichever is older/);
});

test("a timeout keeps the output and exit code the command produced (R3)", () => {
  const p = responseProblem({ version: 2, error_code: "timeout", error: "t", output: "out\n", exit_code: 2, truncated: true }) ?? "";
  assert.match(p, /^timeout: t/);
  assert.match(p, /exit 2/);
  assert.match(p, /out/);
  assert.match(p, /\(output truncated\)/);
});
