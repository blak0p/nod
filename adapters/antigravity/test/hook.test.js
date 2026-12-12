import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const HOOK = fileURLToPath(new URL("../nod/hooks/pretooluse.js", import.meta.url));
const ASK = { decision: "force_ask", reason: "nod: the native dialog will show the full command" };
// agy reads a missing decision as "allow" (hooks.md), so the hook never answers {}:
// a matched call that is not nod gets the plain "ask" an MCP tool gets by default.
const DEFER = { decision: "ask", reason: "nod hook: not a nod call" };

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
  await expectJson(call("plugin_nod_nod_run"), ASK);
});

test("lazy call_mcp_tool with server nod asks (ServerName and serverName)", async () => {
  await expectJson(call("call_mcp_tool", { ServerName: "nod", ToolName: "nod_run" }), ASK);
  await expectJson(call("call_mcp_tool", { serverName: "nod" }), ASK);
});

// B1 / review R1-002: lazy shapes the hook does not know must fail closed.
test("lazy call_mcp_tool: odd shapes that mention nod ask (fail closed)", async () => {
  await expectJson(call("call_mcp_tool", { server_name: "nod", tool_name: "nod_run" }), ASK);
  await expectJson(call("call_mcp_tool", { ServerName: "plugin_nod_nod", ToolName: "nod_run" }), ASK);
  await expectJson(call("call_mcp_tool", { ServerName: "other", ToolName: "nod_run" }), ASK);
  await expectJson(call("call_mcp_tool", '{"ServerName":"nod","ToolName":"nod_run"}'), ASK);
  await expectJson('{"toolCall":{"name":"call_mcp_tool","args":"nod"}}', ASK);
});

test("a matched call that is not nod gets a plain ask, never {} (which agy reads as allow)", async () => {
  await expectJson(call("call_mcp_tool", { ServerName: "context7", ToolName: "x" }), DEFER);
  await expectJson(call("mcp_engram_mem_save"), DEFER);
  await expectJson(call("run_command", { CommandLine: "echo hi" }), DEFER);
});

test("empty, invalid or unknown input fails closed (force_ask)", async () => {
  await expectJson("", ASK);
  await expectJson("{not json", ASK);
  await expectJson("null", ASK);
  await expectJson("42", ASK);
  await expectJson("[1,2]", ASK);
  await expectJson("{}", ASK);
  await expectJson('{"toolCall":null}', ASK);
  await expectJson('{"toolCall":{}}', ASK);
  await expectJson('{"toolCall":{"name":7}}', ASK);
  await expectJson('{"toolCall":{"name":"call_mcp_tool"}}', ASK);
});

test("huge input still exits 0 with valid JSON", async () => {
  await expectJson(JSON.stringify({ toolCall: { name: "run_command", args: { c: "x".repeat(5_000_000) } } }), DEFER);
  await expectJson("y".repeat(5_000_000), ASK);
  await expectJson(call("mcp_nod_nod_run", { command: "x".repeat(5_000_000) }), ASK);
});

// Review R4 / verifier A1: agy's 10 s hook timeout fails open, so the hook
// answers on its own well before it when stdin never closes.
test("stdin that never closes still answers force_ask before the agy timeout", async () => {
  const child = spawn(process.execPath, [HOOK], { stdio: ["pipe", "pipe", "pipe"] });
  child.stdin.write(call("call_mcp_tool", { ServerName: "context7" }).slice(0, 20));
  let out = "";
  child.stdout.on("data", (d) => (out += d));
  const started = Date.now();
  const code = await new Promise((res) => {
    const t = setTimeout(() => { child.kill("SIGKILL"); res("hung"); }, 9000);
    child.on("close", (c) => { clearTimeout(t); res(c); });
  });
  assert.equal(code, 0);
  assert.deepEqual(JSON.parse(out), ASK);
  assert.ok(Date.now() - started < 8000, "must answer well before the 10 s hook timeout");
});

// Verifier advisory 1: a lazy call whose args are an unknown shape (empty or
// not an object/string) is unknown, so it fails closed with force_ask.
test("call_mcp_tool with empty or unknown args shapes force_asks", async () => {
  for (const args of [{}, [], 5, true, "", "   "]) {
    await expectJson(call("call_mcp_tool", args), ASK);
  }
});
