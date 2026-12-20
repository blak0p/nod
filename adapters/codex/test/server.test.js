// S6: the MCP stdio server through its public interface only: spawn
// `node src/server.js`, speak newline-delimited JSON-RPC over pipes, and put
// a fake `nod` core script first on PATH. No package dependencies.

import { test } from "node:test";
import assert from "node:assert/strict";
import { spawn, spawnSync } from "node:child_process";
import { mkdtempSync, mkdirSync, writeFileSync, chmodSync, readFileSync, existsSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { responseProblem } from "../src/request.js";
import { ProtocolMismatchError } from "../src/core.js";

const here = dirname(fileURLToPath(import.meta.url));
const SERVER = join(here, "..", "src", "server.js");
const README = join(here, "..", "README.md");
const T = { timeout: 20000 };
const PKG_VERSION = JSON.parse(readFileSync(join(here, "..", "package.json"), "utf8")).version;
const R = "restart the service";

function pidAlive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function waitFor(fn, ms = 5000) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    const v = fn();
    if (v) return v;
    await sleep(20);
  }
  return undefined;
}

// Fake core: `version` prints protocol (default 2); `exec`
// logs the stdin request to $LOG_DIR/request.json, writes its pid, and
// behaves by the command text.
function makeEnv(t, { protocol = 2, noCore = false, versionDelay = "" } = {}) {
  const dir = mkdtempSync(join(tmpdir(), "nod-codex-test-"));
  t.after(() => {
    // A failing test must not leave the fake core (cat/sleep) running.
    try {
      process.kill(Number(readFileSync(join(dir, "pid"), "utf8").trim()), "SIGKILL");
    } catch {}
    rmSync(dir, { recursive: true, force: true });
  });
  const bindir = join(dir, "bin");
  const script = `#!/bin/sh
if [ "$1" = "version" ]; then ${versionDelay ? `sleep ${versionDelay}; ` : ""}printf '%s\\n' '{"nod":"0.1.0","protocol":${protocol}}'; exit 0; fi
echo started >> "${dir}/spawned"
cat > "${dir}/request.json"
echo $$ > "${dir}/pid"
cmd=$(sed -n 's/.*"command":"\\([^"]*\\)".*/\\1/p' "${dir}/request.json")
case "$cmd" in
  sleep) exec sleep 30 ;;
  fail) printf '%s\\n' '{"version":2,"ok":false,"exit_code":3,"output":"boom [REDACTED]\\n","truncated":false,"error":""}' ;;
  err) printf '%s\\n' '{"version":2,"ok":false,"exit_code":-1,"output":"","truncated":false,"error":"timed out"}' ;;
  garbage) printf '%s\\n' 'not json' ;;
  oldv) printf '%s\\n' '{"version":1,"ok":false,"exit_code":0,"output":"","error":"x"}' ;;
  newv) printf '%s\\n' '{"version":3,"ok":true,"exit_code":0,"output":"","error":""}' ;;
  vmis) printf '%s\\n' '{"version":2,"ok":false,"exit_code":0,"output":"","error":"protocol mismatch: the adapter speaks protocol 1 and this core speaks protocol 2: update the nod adapter through your agent channel","error_code":"version_mismatch"}' ;;
  tmoout) printf '%s\\n' '{"version":2,"ok":false,"exit_code":-1,"output":"partial [REDACTED]","truncated":false,"error":"timed out","error_code":"timeout"}' ;;
  noreason) printf '%s\\n' '{"version":2,"ok":false,"exit_code":0,"output":"","error":"reason is required","error_code":"missing_reason"}' ;;
  denied) printf '%s\\n' '{"version":2,"ok":false,"exit_code":0,"output":"","error":"user denied","error_code":"denied"}' ;;
  nowin) printf '%s\\n' '{"version":2,"ok":false,"exit_code":0,"output":"","error":"no webkit","error_code":"window_unavailable"}' ;;
  tmo) printf '%s\\n' '{"version":2,"ok":false,"exit_code":-1,"output":"","error":"timed out","error_code":"timeout"}' ;;
  trunc) printf '%s\\n' '{"version":2,"ok":true,"exit_code":0,"output":"tail","truncated":true,"error":""}' ;;
  *) printf '%s\\n' '{"version":2,"ok":true,"exit_code":0,"output":"hello [REDACTED]\\n","truncated":false,"error":""}' ;;
esac
`;
  if (!noCore) {
    writeFileSync(join(dir, "nod"), script);
    chmodSync(join(dir, "nod"), 0o755);
    // PATH holds only the fake core's dir plus the directory of node and sh.
    writeFileSync(join(dir, ".keep"), "");
  }
  const env = {
    ...process.env,
    PATH: `${noCore ? join(dir, "empty") : dir}:${dirname(process.execPath)}:/usr/bin:/bin`,
  };
  delete env.NOD_BIN;
  return { dir, env, spawned: () => existsSync(join(dir, "spawned")) };
}

class Client {
  constructor(env, opts = {}) {
    this.proc = spawn(process.execPath, [SERVER], { env, cwd: opts.cwd, stdio: ["pipe", "pipe", "pipe"] });
    this.buf = "";
    this.messages = [];
    this.stderr = "";
    this.waiters = [];
    this.proc.stdout.on("data", (d) => {
      this.buf += d;
      let i;
      while ((i = this.buf.indexOf("\n")) >= 0) {
        const line = this.buf.slice(0, i);
        this.buf = this.buf.slice(i + 1);
        if (line.trim()) this.messages.push(JSON.parse(line));
      }
      this.waiters.forEach((w) => w());
    });
    this.proc.stderr.on("data", (d) => (this.stderr += d));
    this.proc.stdin.on("error", () => {});
    this.exited = new Promise((r) => this.proc.on("exit", (code, sig) => r({ code, sig })));
    this.nextId = 1;
  }
  send(msg) {
    this.proc.stdin.write(`${JSON.stringify(msg)}\n`);
  }
  async response(id, ms = 10000) {
    const end = Date.now() + ms;
    while (Date.now() < end) {
      const m = this.messages.find((x) => x.id === id && ("result" in x || "error" in x));
      if (m) return m;
      await new Promise((r) => {
        this.waiters.push(r);
        setTimeout(r, 50);
      });
    }
    throw new Error(`no response for id ${id}`);
  }
  async request(method, params) {
    const id = this.nextId++;
    this.send({ jsonrpc: "2.0", id, method, params });
    return this.response(id);
  }
  async init() {
    const r = await this.request("initialize", {
      protocolVersion: "2025-06-18",
      capabilities: {},
      clientInfo: { name: "codex-test", version: "0" },
    });
    this.send({ jsonrpc: "2.0", method: "notifications/initialized" });
    return r;
  }
  call(args, id = this.nextId++, name = "sudo") {
    this.send({ jsonrpc: "2.0", id, method: "tools/call", params: { name, arguments: args } });
    return id;
  }
  close() {
    this.proc.stdin.end();
    return this.exited;
  }
}

async function start(t, opts) {
  const e = makeEnv(t, opts);
  const c = new Client(e.env);
  t.after(() => {
    c.proc.kill("SIGKILL");
    c.proc.stdin.destroy();
    c.proc.stdout.destroy();
    c.proc.stderr.destroy();
  });
  return { c, e };
}

test("initialize answers with server info, tools capability and a supported protocol version", T, async (t) => {
  const { c } = await start(t);
  const r = await c.init();
  assert.equal(r.jsonrpc, "2.0");
  assert.equal(r.result.protocolVersion, "2025-06-18");
  assert.ok(r.result.capabilities.tools);
  assert.equal(r.result.serverInfo.name, "nod");
  const r2 = await c.request("ping", {});
  assert.deepEqual(r2.result, {});
});

test("initialize with an unknown protocol version answers with the server's latest", T, async (t) => {
  const { c } = await start(t);
  const r = await c.request("initialize", { protocolVersion: "1999-01-01", capabilities: {}, clientInfo: {} });
  assert.equal(r.result.protocolVersion, "2025-06-18");
});

test("tools/list exposes exactly sudo and secrets with their schemas (S1)", T, async (t) => {
  const { c } = await start(t);
  await c.init();
  const r = await c.request("tools/list", {});
  const tools = r.result.tools;
  assert.deepEqual(tools.map((x) => x.name).sort(), ["secrets", "sudo"]);
  const sudo = tools.find((x) => x.name === "sudo");
  const secrets = tools.find((x) => x.name === "secrets");
  assert.equal(sudo.inputSchema.type, "object");
  assert.deepEqual(sudo.inputSchema.required.slice().sort(), ["command", "reason"]);
  assert.deepEqual(Object.keys(sudo.inputSchema.properties).sort(), ["command", "reason", "timeout_seconds"]);
  assert.equal(sudo.inputSchema.properties.reason.type, "string");
  assert.equal(sudo.inputSchema.properties.reason.maxLength, 200);
  assert.match(sudo.description, /reason.*200 characters/);
  assert.equal(sudo.inputSchema.properties.command.type, "string");
  assert.equal(sudo.inputSchema.properties.timeout_seconds.type, "number");
  assert.deepEqual(secrets.inputSchema.required.slice().sort(), ["command", "reason", "secrets"]);
  assert.deepEqual(Object.keys(secrets.inputSchema.properties).sort(), ["command", "reason", "secrets", "timeout_seconds"]);
  assert.match(secrets.description, /reason.*200 characters/);
  assert.equal(secrets.inputSchema.properties.secrets.type, "array");
  assert.equal(secrets.inputSchema.properties.secrets.items.type, "string");
  assert.equal(secrets.inputSchema.properties.secrets.minItems, 1);
  for (const tool of tools) {
    assert.ok(tool.description.length > 0);
    assert.equal(tool.annotations.destructiveHint, true);
    assert.equal(tool.annotations.openWorldHint, true);
    assert.notEqual(tool.annotations.readOnlyHint, true);
  }
});

test("no harness prompt (S4): the README does not pin prompt mode and the server spawns nothing before tools/call", T, async (t) => {
  const readme = readFileSync(README, "utf8");
  assert.match(readme, /\[mcp_servers\.nod\]/);
  assert.doesNotMatch(readme, /default_tools_approval_mode = "prompt"/);
  assert.match(readme, /default_tools_approval_mode = "approve"/);
  assert.match(readme, /tool_timeout_sec/);
  const { c, e } = await start(t);
  await c.init();
  await c.request("tools/list", {});
  assert.equal(e.spawned(), false, "initialize/list must not spawn the core");
});

test("tools/call runs the core and returns the redacted output as the single text result", T, async (t) => {
  const { c, e } = await start(t);
  await c.init();
  const r = await c.response(c.call({ command: "echo hi", reason: R }));
  assert.equal(r.result.isError, false);
  assert.equal(r.result.content.length, 1);
  assert.equal(r.result.content[0].type, "text");
  assert.equal(r.result.content[0].text, "ok (exit 0)\nhello [REDACTED]");
  const req = JSON.parse(readFileSync(join(e.dir, "request.json"), "utf8"));
  assert.deepEqual(req, {
    version: 2,
    adapter: { name: "codex", version: PKG_VERSION },
    reason: R,
    command: "echo hi",
    cwd: process.cwd(),
    sudo: true,
  });
});

test("each tool sends the right core request and no values", T, async (t) => {
  const { c, e } = await start(t);
  await c.init();
  const r = await c.response(c.call({ command: "echo hi", reason: R, timeout_seconds: 42.9 }, undefined, "sudo"));
  assert.equal(r.result.isError, false);
  const read = () => JSON.parse(readFileSync(join(e.dir, "request.json"), "utf8"));
  assert.deepEqual(read(), {
    version: 2,
    adapter: { name: "codex", version: PKG_VERSION },
    reason: R,
    command: "echo hi",
    cwd: process.cwd(),
    sudo: true,
    timeout_seconds: 42,
  });
  const r2 = await c.response(c.call({ command: "echo hi", reason: R, secrets: ["API_TOKEN", "DB_PASS"] }, undefined, "secrets"));
  assert.equal(r2.result.isError, false);
  const req = read();
  assert.deepEqual(req, {
    version: 2,
    adapter: { name: "codex", version: PKG_VERSION },
    reason: R,
    command: "echo hi",
    cwd: process.cwd(),
    secrets: ["API_TOKEN", "DB_PASS"],
  });
  for (const gone of ["collect_secrets", "collect_sudo_password", "sudo_password", "sudo"]) assert.ok(!(gone in req), gone);
});

test("a stray argument the tool does not declare is rejected and nothing runs (T8)", T, async (t) => {
  const { c, e } = await start(t);
  await c.init();
  // sudo declares command + timeout_seconds: a stray `secrets` list must be
  // rejected, not silently dropped (the command would otherwise run as root
  // without the named secret).
  const r1 = await c.response(c.call({ command: "echo hi", reason: R, secrets: ["API_TOKEN"] }));
  assert.equal(r1.result.isError, true);
  assert.equal(r1.result.content[0].text, "invalid input: unexpected argument: secrets");
  // secrets declares command + secrets + timeout_seconds: a stray `sudo` flag
  // must be rejected, not silently dropped (the command would otherwise run
  // unelevated).
  const r2 = await c.response(c.call({ command: "echo hi", reason: R, secrets: ["API_TOKEN"], sudo: true }, undefined, "secrets"));
  assert.equal(r2.result.isError, true);
  assert.equal(r2.result.content[0].text, "invalid input: unexpected argument: sudo");
  // Several stray keys are all named, sorted.
  const r3 = await c.response(c.call({ command: "echo hi", reason: R, secrets: ["A"], sudo: true, cwd: "/tmp" }));
  assert.equal(r3.result.isError, true);
  assert.equal(r3.result.content[0].text, "invalid input: unexpected arguments: cwd, secrets, sudo");
  assert.equal(e.spawned(), false, "an unexpected argument must not start nod exec");
});

test("a failing command sets isError and keeps exit code and redacted output", T, async (t) => {
  const { c } = await start(t);
  await c.init();
  const r = await c.response(c.call({ command: "fail", reason: R }));
  assert.equal(r.result.isError, true);
  assert.equal(r.result.content[0].text, "failed (exit 3)\nboom [REDACTED]");
});

test("core error field and truncation are reported", T, async (t) => {
  const { c } = await start(t);
  await c.init();
  const r1 = await c.response(c.call({ command: "err", reason: R }));
  assert.equal(r1.result.isError, true);
  assert.equal(r1.result.content[0].text, "error: timed out");
  const r2 = await c.response(c.call({ command: "trunc", reason: R }));
  assert.equal(r2.result.isError, false);
  assert.equal(r2.result.content[0].text, "ok (exit 0)\ntail\n(output truncated)");
});

test("any error spawns nothing or reports isError: invalid input, bad core response, missing core, wrong protocol", T, async (t) => {
  const a = await start(t);
  await a.c.init();
  // Explicit per-tool argument sets (T8, R2-001: the previous loop spread a
  // dead `...(cond ? {} : {})` no-op instead of the tool's own arguments).
  const badInputs = {
    sudo: [{}, { reason: R }, { command: "", reason: R }, { command: 5, reason: R }, { command: "x", reason: R, timeout_seconds: 0 }],
    secrets: [
      {},
      { reason: R },
      { command: "", reason: R },
      { command: 5, reason: R },
      { command: "x", reason: R, timeout_seconds: 0 },
      { command: "x", reason: R },
      { command: "x", reason: R, secrets: [] },
      { command: "x", reason: R, secrets: "A" },
      { command: "x", reason: R, secrets: [1] },
      { command: "x", reason: R, secrets: [""] },
    ],
  };
  for (const [name, bads] of Object.entries(badInputs)) {
    for (const bad of bads) {
      const r = await a.c.response(a.c.call(bad, undefined, name));
      assert.equal(r.result.isError, true, name + JSON.stringify(bad));
      assert.match(r.result.content[0].text, /^invalid input:/);
    }
  }
  assert.equal(a.e.spawned(), false, "invalid input must not start nod exec");

  const g = await a.c.response(a.c.call({ command: "garbage", reason: R }));
  assert.equal(g.result.isError, true);
  assert.match(g.result.content[0].text, /no (valid )?response/);

  const b = await start(t, { noCore: true });
  await b.c.init();
  const rb = await b.c.response(b.c.call({ command: "echo hi", reason: R }));
  assert.equal(rb.result.isError, true);
  assert.match(rb.result.content[0].text, /nod core not found/);

  const p = await start(t, { protocol: 1 });
  await p.c.init();
  const rp = await p.c.response(p.c.call({ command: "echo hi", reason: R }));
  assert.equal(rp.result.isError, true);
  assert.match(rp.result.content[0].text, /protocol mismatch/);
  assert.match(rp.result.content[0].text, /nod update/);
  assert.equal(p.e.spawned(), false, "a protocol mismatch must not start nod exec");
});

test("unknown tool and unknown method are JSON-RPC errors; the server stays alive", T, async (t) => {
  const { c } = await start(t);
  await c.init();
  const id = c.nextId++;
  c.send({ jsonrpc: "2.0", id, method: "tools/call", params: { name: "nod_run", arguments: {} } });
  const r = await c.response(id);
  assert.ok(r.error);
  const r2 = await c.request("nope/nothing", {});
  assert.equal(r2.error.code, -32601);
  const r3 = await c.request("ping", {});
  assert.deepEqual(r3.result, {});
});

test("notifications/cancelled kills the in-flight child and sends no response (S4)", T, async (t) => {
  const { c, e } = await start(t);
  await c.init();
  const id = c.call({ command: "sleep", reason: R });
  const pid = Number(await waitFor(() => existsSync(join(e.dir, "pid")) && readFileSync(join(e.dir, "pid"), "utf8").trim()));
  assert.ok(pid > 0, "child never started");
  assert.ok(pidAlive(pid));
  c.send({ jsonrpc: "2.0", method: "notifications/cancelled", params: { requestId: id, reason: "user" } });
  const dead = await waitFor(() => !pidAlive(pid));
  assert.ok(dead, "child must be dead after cancel");
  await sleep(200);
  assert.equal(c.messages.find((m) => m.id === id), undefined, "a cancelled request gets no response");
  const r = await c.request("ping", {});
  assert.deepEqual(r.result, {});
});

test("a call cancelled before the core starts never runs it (interrupted approval never runs later)", T, async (t) => {
  // Slow version probe so the cancel deterministically arrives while the
  // core is still being probed: exec must never be spawned at all.
  const { c, e } = await start(t, { versionDelay: 0.3 });
  await c.init();
  const id = c.call({ command: "sleep", reason: R });
  c.send({ jsonrpc: "2.0", method: "notifications/cancelled", params: { requestId: id } });
  await sleep(800);
  assert.equal(e.spawned(), false, "a cancel before spawn must never start nod exec");
  assert.equal(existsSync(join(e.dir, "request.json")), false, "a cancel before spawn must not write a request");
  assert.equal(c.messages.find((m) => m.id === id), undefined);
  // A cancel for an unknown/finished id is ignored.
  c.send({ jsonrpc: "2.0", method: "notifications/cancelled", params: { requestId: 999 } });
  assert.deepEqual((await c.request("ping", {})).result, {});
});

test("stdin close shuts the server down and kills in-flight children", T, async (t) => {
  const { c, e } = await start(t);
  await c.init();
  c.call({ command: "sleep", reason: R });
  const pid = Number(await waitFor(() => existsSync(join(e.dir, "pid")) && readFileSync(join(e.dir, "pid"), "utf8").trim()));
  assert.ok(pid > 0);
  const exit = await c.close();
  assert.equal(exit.code, 0);
  assert.ok(await waitFor(() => !pidAlive(pid)), "child must be dead after shutdown");
});

test("the server writes nothing to stderr and ignores malformed lines", T, async (t) => {
  const { c } = await start(t);
  c.proc.stdin.write("this is not json\n");
  await c.init();
  await c.response(c.call({ command: "echo hi", reason: R, secrets: ["API_TOKEN"] }, undefined, "secrets"));
  await c.close();
  assert.equal(c.stderr, "");
  const parse = c.messages.find((m) => m.error && m.error.code === -32700);
  assert.ok(parse, "malformed JSON gets a parse error");
});

// Real-core integration test (needs a real `nod` on PATH; skipped otherwise).
// SAFETY (T8 follow-up): this test must never reach /usr/bin/sudo. A fake
// `sudo` stub sits first on the PATH of the spawned server, so every `sudo`
// the core resolves (Elevate and prepareSudo both exec.LookPath("sudo") on
// the inherited PATH) is the stub: it drops `-A` and execs the command as the
// test user. The stub logs its argv — the log is the proof the real sudo was
// never reached. The command itself needs no password through the stub, but
// nod's own Run/Deny window still appears (the only approval) and needs the
// user within the wait windows below.
const FAKE_SUDO_STUB = "#!/bin/sh\nif [ \"$1\" = -A ]; then shift; fi\nprintf '%s\\n' \"$*\" >> \"$SUDO_LOG\"\nexec \"$@\"\n";

test("real nod: cancel kills the command's process tree (grandchild dies)", { timeout: 30000 }, async (t) => {
  // Opens a real window on the desktop and needs a human: opt-in only.
  if (process.env.NOD_TEST_REAL_WINDOW !== "1") {
    t.skip("opens a real nod approval window: set NOD_TEST_REAL_WINDOW=1 to run it");
    return;
  }
  const found = spawnSync("sh", ["-c", "command -v nod"], { encoding: "utf8" });
  if (found.status !== 0 || !found.stdout.trim()) {
    t.skip("no real nod on PATH");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-codex-real-"));
  const fakeBin = join(dir, "fakebin");
  mkdirSync(fakeBin);
  writeFileSync(join(fakeBin, "sudo"), FAKE_SUDO_STUB);
  chmodSync(join(fakeBin, "sudo"), 0o755);
  const sudoLog = join(dir, "sudo.log");
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  // The request carries no cwd, so the core runs the command in the MCP
  // server's working directory; spawn the server with cwd = dir so the
  // grandchild's pidfile lands there. PATH: the fake sudo stub first (the
  // core's LookPath("sudo") must find it), then the ambient PATH (real nod).
  const c = new Client(
    { ...process.env, PATH: `${fakeBin}:${process.env.PATH}`, SUDO_LOG: sudoLog },
    { cwd: dir },
  );
  t.after(() => c.proc.kill("SIGKILL"));
  await c.init();
  const id = c.call({ command: "sleep 300 & echo $! > pidfile; wait", reason: R });
  // Generous window: the Run/Deny approval and the password field are answered
  // by a human in nod's native window (the only approval, S4).
  const pid = Number(await waitFor(() => existsSync(join(dir, "pidfile")) && readFileSync(join(dir, "pidfile"), "utf8").trim(), 20000));
  assert.ok(pid > 0, "grandchild never started");
  // Proof the core went through the stub, never /usr/bin/sudo: the stub logged
  // the elevated argv (sudo -A dropped, the shell command as-is). Assert the
  // log exists first so a missing stub fails with a clear message, not ENOENT
  // (review R3-001).
  assert.ok(existsSync(sudoLog), "the fake sudo stub never ran: no sudo log was written (stub missing from PATH?)");
  const stubLog = readFileSync(sudoLog, "utf8");
  assert.ok(
    stubLog.includes("/bin/sh -c sleep 300 & echo $! > pidfile; wait"),
    `the fake sudo stub never received the elevated argv; log: ${stubLog}`,
  );
  t.after(() => {
    try {
      process.kill(pid, "SIGKILL");
    } catch {}
  });
  assert.ok(pidAlive(pid), "grandchild must be running before cancel");
  c.send({ jsonrpc: "2.0", method: "notifications/cancelled", params: { requestId: id, reason: "user" } });
  const dead = await waitFor(() => !pidAlive(pid), 8000);
  assert.ok(dead, "the background grandchild must die after notifications/cancelled (needs the core SIGTERM tree-kill fix, T5)");
});


test("a missing, empty, multi-line or over-long reason is refused before the core runs (S2)", T, async (t) => {
  const { c, e } = await start(t);
  await c.init();
  const bad = [undefined, "", "   ", "line one\nline two", "tab\there", "x".repeat(201), 5];
  for (const reason of bad) {
    for (const [name, extra] of [["sudo", {}], ["secrets", { secrets: ["A"] }]]) {
      const r = await c.response(c.call({ command: "echo hi", reason, ...extra }, undefined, name));
      assert.equal(r.result.isError, true, JSON.stringify(reason));
      assert.match(r.result.content[0].text, /^invalid input: reason /);
    }
  }
  assert.equal(e.spawned(), false, "a bad reason must not start nod exec");
  const ok = await c.response(c.call({ command: "echo hi", reason: "é".repeat(200) }));
  assert.equal(ok.result.isError, false, "200 characters (not bytes) are allowed");
});

test("the adapter name defaults to codex and --adapter overrides it (antigravity reuses this server)", T, async (t) => {
  const e = makeEnv(t);
  const proc = spawn(process.execPath, [SERVER, "--adapter", "antigravity"], { env: e.env, stdio: ["pipe", "pipe", "pipe"] });
  t.after(() => {
    proc.kill("SIGKILL");
    proc.stdin.destroy();
    proc.stdout.destroy();
    proc.stderr.destroy();
  });
  proc.stdin.on("error", () => {});
  const call = { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "sudo", arguments: { command: "echo hi", reason: R } } };
  proc.stdin.write(`${JSON.stringify(call)}\n`);
  // The fake core's `cat` may have written only part of the request: wait
  // until it parses, and fail (fast) with a clear message if it never does.
  const req = await waitFor(() => {
    try {
      return JSON.parse(readFileSync(join(e.dir, "request.json"), "utf8"));
    } catch {
      return undefined;
    }
  });
  assert.ok(req, "the fake core received a complete JSON request");
  assert.equal(req.adapter.name, "antigravity");
});

test("a response of another version is refused naming what to update (S1)", T, async (t) => {
  const { c } = await start(t);
  await c.init();
  const old = await c.response(c.call({ command: "oldv", reason: R }));
  assert.equal(old.result.isError, true);
  assert.match(old.result.content[0].text, /^protocol mismatch: the core answered with protocol 1/);
  assert.match(old.result.content[0].text, /`nod update`/);
  const neu = await c.response(c.call({ command: "newv", reason: R }));
  assert.equal(neu.result.isError, true);
  assert.match(neu.result.content[0].text, /protocol 3/);
  assert.match(neu.result.content[0].text, /nod setup --agents codex/);
  const vm = await c.response(c.call({ command: "vmis", reason: R }));
  assert.equal(vm.result.isError, true);
  assert.match(vm.result.content[0].text, /^protocol mismatch: the adapter speaks protocol 1/);
  assert.doesNotMatch(vm.result.content[0].text, /protocol mismatch: protocol mismatch/);
  assert.doesNotMatch(vm.result.content[0].text, /whichever is older/);
});

test("error_code values surface as clear tool errors (S1, S2)", T, async (t) => {
  const { c } = await start(t);
  await c.init();
  const cases = [
    ["noreason", /^refused, nothing ran: reason is required.*one-line reason of at most 200 characters/],
    ["denied", /^denied: the user denied the command.*nothing ran/],
    ["nowin", /^nod's approval window could not open, nothing ran: no webkit/],
    ["tmo", /^timeout: timed out/],
  ];
  for (const [command, re] of cases) {
    const r = await c.response(c.call({ command, reason: R }));
    assert.equal(r.result.isError, true, command);
    assert.match(r.result.content[0].text, re, command);
  }
});

test("responseProblem relays the core's version_mismatch once, without the generic hint (A1)", () => {
  const p = responseProblem({ version: 2, error_code: "version_mismatch", error: "protocol mismatch: x" });
  assert.equal(p, "protocol mismatch: x");
  assert.doesNotMatch(p, /protocol mismatch: protocol mismatch/);
  const bare = responseProblem({ version: 2, error_code: "version_mismatch", error: "unsupported" });
  assert.equal(bare, "protocol mismatch: unsupported");
  const none = responseProblem({ version: 2, error_code: "version_mismatch" });
  assert.match(none, /whichever is older/);
});

test("a timeout keeps the output and exit code the command produced (R3)", T, async (t) => {
  const { c } = await start(t);
  await c.init();
  const r = await c.response(c.call({ command: "tmoout", reason: R }));
  assert.equal(r.result.isError, true);
  assert.match(r.result.content[0].text, /^timeout: timed out/);
  assert.match(r.result.content[0].text, /exit -1/);
  assert.match(r.result.content[0].text, /partial \[REDACTED\]/);
  const p = responseProblem({ version: 2, error_code: "timeout", error: "t", output: "out\n", exit_code: 2, truncated: true });
  assert.match(p, /^timeout: t/);
  assert.match(p, /out/);
  assert.match(p, /\(output truncated\)/);
});

test("--adapter without a value exits at startup with a clear stderr error (R2-003)", T, async () => {
  for (const args of [["--adapter"], ["--adapter", "--other"]]) {
    const r = spawnSync(process.execPath, [SERVER, ...args], { encoding: "utf8", timeout: 5000 });
    assert.equal(r.status, 1, args.join(" "));
    assert.match(r.stderr, /--adapter needs a value/);
  }
});

test("ProtocolMismatchError for a newer core names the exact setup command (D5)", () => {
  assert.match(new ProtocolMismatchError(3, "antigravity").message, /`nod setup --agents antigravity`/);
  assert.match(new ProtocolMismatchError(3).message, /`nod setup --agents codex`/);
});

test("tool descriptions state the per-OS shell and secret syntax", async () => {
  const { SECRETS_TOOL, SUDO_TOOL } = await import("../src/server.js");
  assert.match(SECRETS_TOOL.description, /\$env:NAME/);
  assert.match(SECRETS_TOOL.description, /\$NAME/);
  assert.match(SECRETS_TOOL.inputSchema.properties.command.description, /\$env:NAME/);
  assert.match(SUDO_TOOL.description, /PowerShell on Windows/);
});
