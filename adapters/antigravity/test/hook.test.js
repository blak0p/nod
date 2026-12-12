import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const HOOK = fileURLToPath(new URL("../nod/hooks/pretooluse.js", import.meta.url));
const ASK = { decision: "force_ask", reason: "nod: the native dialog will show the full command" };

function run(stdin, timeoutMs = 10000) {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [HOOK], { stdio: ["pipe", "pipe", "pipe"] });
    let out = "";
    let err = "";
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error("hook timed out"));
    }, timeoutMs);
    child.stdout.on("data", (d) => (out += d));
    child.stderr.on("data", (d) => (err += d));
    child.on("close", (code) => {
      clearTimeout(timer);
      resolve({ code, out, err });
    });
    child.stdin.on("error", () => {});
    child.stdin.end(stdin);
  });
}

async function expectJson(stdin, expected) {
  const r = await run(stdin);
  assert.equal(r.code, 0, r.err);
  assert.deepEqual(JSON.parse(r.out), expected);
  return r;
}

const call = (name, args = {}) =>
  JSON.stringify({ hookEventName: "PreToolUse", stepIdx: 1, toolCall: { id: "t", name, args } });

test("eager nod tool name asks", async () => {
  await expectJson(call("mcp_nod_nod_run", { command: "ls" }), ASK);
  await expectJson(call("mcp_nod_whatever"), ASK);
});

test("any name containing nod_run asks", async () => {
  await expectJson(call("nod_run"), ASK);
  await expectJson(call("nod__nod_run"), ASK);
});

test("lazy call_mcp_tool with server nod asks (ServerName and serverName)", async () => {
  await expectJson(call("call_mcp_tool", { ServerName: "nod", ToolName: "nod_run" }), ASK);
  await expectJson(call("call_mcp_tool", { serverName: "nod" }), ASK);
});

test("other servers and tools pass through with {}", async () => {
  await expectJson(call("call_mcp_tool", { ServerName: "context7", ToolName: "x" }), {});
  await expectJson(call("mcp_engram_mem_save"), {});
  await expectJson(call("run_command", { CommandLine: "echo nod nod_run" }), {});
  await expectJson(call("mcp_nodes_list"), {});
});

test("empty stdin: exit 0, {}", async () => {
  await expectJson("", {});
});

test("invalid JSON: conservative on nod mention, else {}", async () => {
  await expectJson("{not json", {});
  await expectJson("{not json nod_run", ASK);
  await expectJson("garbage mcp_nod_x", ASK);
});

test("non-object JSON", async () => {
  await expectJson("null", {});
  await expectJson("42", {});
  await expectJson('"hello"', {});
  await expectJson("[1,2]", {});
  await expectJson('"nod_run"', ASK);
});

test("missing or odd fields", async () => {
  await expectJson("{}", {});
  await expectJson('{"toolCall":null}', {});
  await expectJson('{"toolCall":{}}', {});
  await expectJson('{"toolCall":{"name":7}}', {});
  await expectJson('{"toolCall":{"name":"call_mcp_tool"}}', {});
  await expectJson('{"toolCall":{"name":"call_mcp_tool","args":"nod"}}', {});
  await expectJson('{"toolCall":{"name":7,"args":{"x":"nod_run"}}}', ASK);
});

test("huge input still exits 0 with valid JSON", async () => {
  await expectJson(JSON.stringify({ toolCall: { name: "run_command", args: { c: "x".repeat(5_000_000) } } }), {});
  await expectJson("y".repeat(5_000_000), {});
  await expectJson(call("mcp_nod_nod_run", { command: "x".repeat(5_000_000) }), ASK);
});
