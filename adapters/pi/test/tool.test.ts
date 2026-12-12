// Tool-execute level tests (pi-rpc-mode S11): build the nod_sudo execute
// (createExecute) and call it with
// fake contexts. src/tool.ts imports no Pi package, so no dependency is needed.

import { test } from "node:test";
import assert from "node:assert/strict";
import { createExecute, NO_UI_MESSAGE } from "../src/tool.ts";
import { DENIED_MESSAGE } from "../src/rpc-approval.ts";


// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Execute = (...args: any[]) => Promise<unknown>;

function loadTool(kind: "sudo" | "secrets" = "sudo", core?: unknown): Execute {
  // The TUI path's pi-tui functions are never reached by these tests.
  const unused = () => { throw new Error("pi-tui function must not be called"); };
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  return createExecute({ decodeKittyPrintable: unused, isKeyRelease: unused, parseKey: unused, truncateToWidth: unused, visibleWidth: unused, wrapTextWithAnsi: unused } as any, kind, core as any);
}

function makeCtx(mode: string, hasUI: boolean, answer?: unknown) {
  const calls: string[] = [];
  const ui = {
    select: async () => { calls.push("select"); return answer; },
    input: async () => { calls.push("input"); return undefined; },
    custom: async () => { calls.push("custom"); return { approved: false, values: {} }; },
  };
  return { ctx: { mode, hasUI, cwd: "/tmp", ui }, calls };
}

const params = { command: "echo hi" };
const secretParams = { command: "echo $A", secrets: ["A"] };
const noUiError = (err: unknown) => {
  assert.ok(err instanceof Error);
  assert.equal(err.message, NO_UI_MESSAGE);
  return true;
};

for (const [mode, hasUI] of [["print", true], ["json", true], ["rpc", false], ["tui", false]] as const) {
  test(`nod_sudo execute: mode ${mode} hasUI ${hasUI} refuses and touches no UI`, { timeout: 5000 }, async () => {
    const execute = loadTool();
    const { ctx, calls } = makeCtx(mode, hasUI, "Run");
    await assert.rejects(() => execute("id", params, undefined, undefined, ctx), noUiError);
    assert.deepEqual(calls, []);
  });
}

test("nod_sudo execute: tui mode never calls select (takes the TUI path)", { timeout: 5000 }, async () => {
  const execute = loadTool();
  const { ctx, calls } = makeCtx("tui", true, "Run");
  // A nonexistent core binary makes the TUI path fail deterministically at
  // findCore, before any modal: nothing real is spawned and nothing hangs.
  const saved = process.env.NOD_BIN;
  process.env.NOD_BIN = "/nonexistent/nod-test-binary";
  try {
    await assert.rejects(() => execute("id", params, undefined, undefined, ctx));
  } finally {
    if (saved === undefined) delete process.env.NOD_BIN;
    else process.env.NOD_BIN = saved;
  }
  assert.ok(!calls.includes("select"));
  assert.ok(!calls.includes("input"));
});

// ---- two tools: request building, RPC and UI modes, invalid input (S1, S4, S5)

function fakeCore() {
  const requests: any[] = [];
  const log: string[] = [];
  return {
    requests, log,
    core: {
      findCore: async () => { log.push("findCore"); return { bin: "fake-nod", version: {} }; },
      runExecRedacted: async (_b: string, req: unknown, secretValues: string[]) => {
        log.push("exec"); requests.push({ req, secretValues });
        return { version: 1, ok: true, exit_code: 0, output: "hi\n" };
      },
    },
  };
}

function uiCtx(result: unknown) {
  const calls: string[] = [];
  const ui = {
    select: async () => { calls.push("select"); return "Run"; },
    input: async () => { calls.push("input"); return undefined; },
    confirm: async () => { calls.push("confirm"); return true; },
    custom: async () => { calls.push("custom"); return result; },
  };
  return { ctx: { mode: "tui", hasUI: true, cwd: "/w", ui }, calls };
}

test("nod_sudo rpc: sends collect_sudo_password, no prompt through Pi's ui", async () => {
  const { core, requests, log } = fakeCore();
  const { ctx, calls } = makeCtx("rpc", true);
  const text = await loadTool("sudo", core)("id", { command: "apt update", timeout_seconds: 9 }, undefined, undefined, ctx);
  assert.deepEqual(requests[0].req, { version: 1, command: "apt update", cwd: "/tmp", collect_sudo_password: true, timeout_seconds: 9 });
  assert.deepEqual(calls, []);
  assert.deepEqual(log, ["findCore", "exec"]);
  assert.match((text as any).content[0].text, /^ok \(exit 0\)/);
});

test("nod_secrets rpc: sends collect_secrets with names only, no prompt through Pi's ui", async () => {
  const { core, requests } = fakeCore();
  const { ctx, calls } = makeCtx("rpc", true);
  await loadTool("secrets", core)("id", secretParams, undefined, undefined, ctx);
  assert.deepEqual(requests[0].req, { version: 1, command: "echo $A", cwd: "/tmp", collect_secrets: ["A"] });
  assert.deepEqual(calls, []);
});

test("nod_sudo ui: the modal is the only approval; sends sudo_password", async () => {
  const { core, requests } = fakeCore();
  const { ctx, calls } = uiCtx({ approved: true, values: {}, sudoPassword: "pw" });
  await loadTool("sudo", core)("id", params, undefined, undefined, ctx);
  assert.deepEqual(calls, ["custom"]);
  assert.deepEqual(requests[0].req, { version: 1, command: "echo hi", cwd: "/w", sudo_password: "pw" });
  assert.deepEqual(requests[0].secretValues, ["pw"]);
});

test("nod_secrets ui: the modal is the only approval; sends secrets values", async () => {
  const { core, requests } = fakeCore();
  const { ctx, calls } = uiCtx({ approved: true, values: { A: "v1" } });
  await loadTool("secrets", core)("id", secretParams, undefined, undefined, ctx);
  assert.deepEqual(calls, ["custom"]);
  assert.deepEqual(requests[0].req, { version: 1, command: "echo $A", cwd: "/w", secrets: { A: "v1" } });
});

test("ui: Deny in the modal runs nothing", async () => {
  const { core, log } = fakeCore();
  const { ctx } = uiCtx({ approved: false, values: {} });
  await assert.rejects(() => loadTool("secrets", core)("id", secretParams, undefined, undefined, ctx), (e: any) => e.message === DENIED_MESSAGE);
  assert.ok(!log.includes("exec"));
});

const invalid: [string, "sudo" | "secrets", unknown][] = [
  ["sudo without command", "sudo", {}],
  ["sudo with empty command", "sudo", { command: "" }],
  ["sudo with non-string command", "sudo", { command: 5 }],
  ["sudo with bad timeout", "sudo", { command: "x", timeout_seconds: -1 }],
  ["secrets without secrets", "secrets", { command: "x" }],
  ["secrets with empty list", "secrets", { command: "x", secrets: [] }],
  ["secrets with non-string name", "secrets", { command: "x", secrets: [1] }],
  ["secrets with empty name", "secrets", { command: "x", secrets: [""] }],
  ["secrets without command", "secrets", { secrets: ["A"] }],
];
for (const mode of ["tui", "rpc"]) {
  for (const [name, kind, p] of invalid) {
    test(`invalid input (${mode}): ${name} is rejected, nothing spawned, no UI`, async () => {
      const { core, log } = fakeCore();
      const { ctx, calls } = makeCtx(mode, true);
      await assert.rejects(() => loadTool(kind, core)("id", p, undefined, undefined, ctx), /^Error: invalid input: /);
      assert.deepEqual(log, []);
      assert.deepEqual(calls, []);
    });
  }
}

// T8 follow-up: the README promises unsafe-char / unsafe-layout / secret-name
// screening before anything spawns in EVERY mode; the TUI path must run the
// same checks (same error messages as handleRpc) before the core probe and the
// modal, so such a command never reaches nod's window.
for (const [name, kind, p, re] of [
  ["terminal control characters", "sudo", { command: "echo hi\x1b" }, /ESC \(U\+001B\)/],
  ["invisible/bidi Unicode", "sudo", { command: "echo\u200B hi" }, /invisible\/format character/],
  ["unsafe layout (padding)", "sudo", { command: "echo hi\n#\n#\n#\n#\n" }, /blank or comment-only lines/],
  ["invalid secret name", "secrets", { command: "echo $A", secrets: ["NOD_TOKEN"] }, /NOD_ secret prefix is reserved/],
  ["secret name with hostile characters", "secrets", { command: "echo $A", secrets: ["X\nY"] }, /invalid secret name/],
] as [string, "sudo" | "secrets", unknown, RegExp][]) {
  test(`tui: ${name} are rejected before the core probe and the modal`, async () => {
    const { core, log } = fakeCore();
    const { ctx, calls } = makeCtx("tui", true);
    await assert.rejects(() => loadTool(kind, core)("id", p, undefined, undefined, ctx), re);
    assert.deepEqual(log, [], "no core probe and no spawn");
    assert.deepEqual(calls, [], "the modal never opens");
  });
}
