import { test } from "node:test";
import assert from "node:assert/strict";
import { buildRequest, formatResult, redact } from "../src/request.ts";

test("buildRequest: builds the protocol v1 request shape", () => {
  const req = buildRequest({
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    cwd: "/tmp/proj",
    secrets: { API_TOKEN: "s3cret" },
    sudoPassword: "pw",
    timeoutSeconds: 42,
  });
  assert.deepEqual(req, {
    version: 1,
    command: `curl -H "Authorization: Bearer $API_TOKEN" https://example.com`,
    cwd: "/tmp/proj",
    secrets: { API_TOKEN: "s3cret" },
    sudo_password: "pw",
    timeout_seconds: 42,
  });
});

test("buildRequest: omits empty optional fields", () => {
  assert.deepEqual(buildRequest({ command: "echo hi" }), {
    version: 1,
    command: "echo hi",
  });
});

test("buildRequest: collect fields carry NAMES/flags only, never values (pi-rpc-mode S3)", () => {
  const req = buildRequest({
    command: "curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com",
    cwd: "/tmp/proj",
    collectSecrets: ["API_TOKEN"],
    collectSudoPassword: true,
    timeoutSeconds: 42,
  });
  assert.deepEqual(req, {
    version: 1,
    command: `curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com`,
    cwd: "/tmp/proj",
    collect_secrets: ["API_TOKEN"],
    collect_sudo_password: true,
    timeout_seconds: 42,
  });
  assert.ok(!("secrets" in req));
  assert.ok(!("sudo_password" in req));
});

test("buildRequest: empty collect fields are omitted", () => {
  const req = buildRequest({ command: "echo hi", collectSecrets: [], collectSudoPassword: false });
  assert.deepEqual(req, { version: 1, command: "echo hi" });
});

test("formatResult: ok prints the first line and the output", () => {
  const text = formatResult(
    { version: 1, ok: true, exit_code: 0, output: "hi\n", truncated: false, error: "" },
    [],
  );
  assert.equal(text, "ok (exit 0)\nhi");
});

test("formatResult: ok with no output is just the first line", () => {
  const text = formatResult(
    { version: 1, ok: true, exit_code: 0, output: "", truncated: false, error: "" },
    [],
  );
  assert.equal(text, "ok (exit 0)");
});

test("formatResult: a non-zero exit prints failed with the exit code", () => {
  const text = formatResult(
    { version: 1, ok: false, exit_code: 3, output: "boom\n", truncated: false, error: "" },
    [],
  );
  assert.equal(text, "failed (exit 3)\nboom");
});

test("formatResult: an error response prints error: <error>", () => {
  const text = formatResult(
    { version: 1, ok: false, exit_code: -1, output: "", truncated: false, error: "command timed out" },
    [],
  );
  assert.equal(text, "error: command timed out");
});

test("formatResult: truncated output is noted", () => {
  const text = formatResult(
    { version: 1, ok: true, exit_code: 0, output: "tail", truncated: true, error: "" },
    [],
  );
  assert.equal(text, "ok (exit 0)\ntail\n(output truncated)");
});

test("redact: replaces every secret value with [REDACTED]", () => {
  const out = redact("token=s3cr3t used pw here s3cr3t again", ["s3cr3t", "pw"]);
  assert.equal(out, "token=[REDACTED] used [REDACTED] here [REDACTED] again");
});

test("redact: skips empty values so nothing spurious is replaced", () => {
  assert.equal(redact("plain text", [""]), "plain text");
});

test("formatResult: adapter-side redaction covers output and error (defense in depth)", () => {
  const text = formatResult(
    {
      version: 1,
      ok: false,
      exit_code: 1,
      output: "leaked s3cr3t value",
      truncated: false,
      error: "failed with s3cr3t",
    },
    ["s3cr3t"],
  );
  assert.equal(text, "error: failed with [REDACTED]\nleaked [REDACTED] value");
});
