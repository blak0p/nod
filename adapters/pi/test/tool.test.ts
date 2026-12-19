// Tool-execute tests: the same path in tui and rpc modes. The adapter never
// opens an approval UI or collects a value: it sends names/flags to the core,
// whose own window is the only approval. The core is an injected fake.

import { test } from "node:test";
import assert from "node:assert/strict";
import { createExecute, NO_UI_MESSAGE, CANCELLED_MESSAGE, ABORTED_MESSAGE } from "../src/tool.ts";

function fakeCore(resp: Record<string, unknown> = { version: 2, ok: true, exit_code: 0, output: "hi\n" }, execError?: Error) {
  const requests: any[] = [];
  const log: string[] = [];
  return {
    requests,
    log,
    core: {
      findCore: async () => {
        log.push("findCore");
        return { bin: "fake-nod", version: {} };
      },
      runExec: async (_b: string, req: unknown, _signal?: AbortSignal) => {
        log.push("exec");
        requests.push(req);
        if (execError) throw execError;
        return resp as any;
      },
    },
  };
}

function makeCtx(mode: string, hasUI: boolean, cwd = "/w") {
  const calls: string[] = [];
  const ui = new Proxy({}, { get: (_t, name) => async () => { calls.push(String(name)); return undefined; } });
  return { ctx: { mode, hasUI, cwd, ui }, calls };
}

const R = { reason: "to test it" };
const sudoParams = { command: "apt update", ...R };
const secretParams = { command: "echo $A", secrets: ["A"], ...R };

for (const [mode, hasUI] of [["print", true], ["json", true], ["rpc", false], ["tui", false]] as const) {
  test(`mode ${mode} hasUI ${hasUI} refuses and touches nothing`, async () => {
    const { core, log } = fakeCore();
    const { ctx, calls } = makeCtx(mode, hasUI);
    await assert.rejects(() => createExecute("sudo", core)("id", sudoParams, undefined, undefined, ctx), (e: any) => e.message === NO_UI_MESSAGE);
    assert.deepEqual(log, []);
    assert.deepEqual(calls, []);
  });
}

// The core decodes timeout_seconds as an integer: a fraction is floored like
// Codex does, never sent as 1.5 (which the core refuses as invalid_request).
test("a fractional timeout_seconds is floored before it reaches the core", async () => {
  const { core, requests } = fakeCore();
  const { ctx } = makeCtx("tui", true);
  await createExecute("sudo", core)("id", { ...sudoParams, timeout_seconds: 1.5 }, undefined, undefined, ctx);
  assert.equal(requests[0].timeout_seconds, 1);
});

for (const mode of ["tui", "rpc"]) {
  test(`nod_sudo ${mode}: sends the v2 request with sudo, no Pi ui call`, async () => {
    const { core, requests, log } = fakeCore();
    const { ctx, calls } = makeCtx(mode, true);
    const out = await createExecute("sudo", core)("id", { ...sudoParams, timeout_seconds: 9 }, undefined, undefined, ctx);
    assert.equal(requests.length, 1);
    assert.equal(requests[0].version, 2);
    assert.equal(requests[0].adapter.name, "pi");
    assert.equal(typeof requests[0].adapter.version, "string");
    assert.equal(requests[0].reason, "to test it");
    assert.equal(requests[0].command, "apt update");
    assert.equal(requests[0].cwd, "/w");
    assert.equal(requests[0].sudo, true);
    assert.equal(requests[0].timeout_seconds, 9);
    assert.ok(!("secrets" in requests[0]));
    assert.deepEqual(calls, []);
    assert.deepEqual(log, ["findCore", "exec"]);
    assert.equal(out.content[0].text, "ok (exit 0)\nhi");
  });

  test(`nod_secrets ${mode}: sends secret NAMES only, no Pi ui call`, async () => {
    const { core, requests } = fakeCore();
    const { ctx, calls } = makeCtx(mode, true);
    await createExecute("secrets", core)("id", secretParams, undefined, undefined, ctx);
    assert.deepEqual(Object.keys(requests[0]).sort(), ["adapter", "command", "cwd", "reason", "secrets", "version"]);
    assert.deepEqual(requests[0].secrets, ["A"]);
    assert.deepEqual(calls, []);
  });
}

test("a relative ctx.cwd is sent absolute", async () => {
  const { core, requests } = fakeCore();
  const { ctx } = makeCtx("rpc", true, "rel/dir");
  await createExecute("sudo", core)("id", sudoParams, undefined, undefined, ctx);
  assert.ok(requests[0].cwd.startsWith("/"));
  assert.ok(requests[0].cwd.endsWith("/rel/dir"));
});

const invalid: [string, "sudo" | "secrets", unknown, RegExp][] = [
  ["no command", "sudo", { ...R }, /^Error: invalid input: command/],
  ["empty command", "sudo", { command: "", ...R }, /^Error: invalid input: command/],
  ["bad timeout", "sudo", { command: "x", ...R, timeout_seconds: 0 }, /^Error: invalid input: timeout_seconds/],
  ["no reason (sudo)", "sudo", { command: "x" }, /^Error: invalid input: reason is required/],
  ["no reason (secrets)", "secrets", { command: "x", secrets: ["A"] }, /^Error: invalid input: reason is required/],
  ["empty reason", "sudo", { command: "x", reason: "" }, /^Error: invalid input: reason is required/],
  ["multi-line reason", "sudo", { command: "x", reason: "a\nb" }, /^Error: invalid input: reason must be one line/],
  ["control character in reason", "sudo", { command: "x", reason: "a\x07b" }, /control characters/],
  ["201-character reason", "sudo", { command: "x", reason: "a".repeat(201) }, /^Error: invalid input: reason is over 200/],
  ["names missing", "secrets", { command: "x", ...R }, /^Error: invalid input: secrets/],
  ["names empty list", "secrets", { command: "x", secrets: [], ...R }, /^Error: invalid input: secrets/],
  ["name empty", "secrets", { command: "x", secrets: [""], ...R }, /^Error: invalid input: each secret/],
  ["name hostile", "secrets", { command: "x", secrets: ["X\nY"], ...R }, /invalid secret name/],
  ["name reserved", "secrets", { command: "x", secrets: ["NOD_X"], ...R }, /NOD_ secret prefix/],
  ["control char in command", "sudo", { command: "echo\x1b", ...R }, /ESC \(U\+001B\)/],
  ["invisible char in command", "sudo", { command: "echo​ hi", ...R }, /invisible\/format character/],
  ["padded command", "sudo", { command: "echo hi\n#\n#\n#\n#\n", ...R }, /blank or comment-only lines/],
];
for (const mode of ["tui", "rpc"]) {
  for (const [name, kind, p, re] of invalid) {
    test(`invalid input (${mode}): ${name} is rejected before any core call`, async () => {
      const { core, log } = fakeCore();
      const { ctx, calls } = makeCtx(mode, true);
      await assert.rejects(() => createExecute(kind, core)("id", p, undefined, undefined, ctx), re);
      assert.deepEqual(log, []);
      assert.deepEqual(calls, []);
    });
  }
}

test("core problems become tool errors: denied, missing_reason, window_unavailable, version_mismatch, timeout", async () => {
  const cases: [Record<string, unknown>, RegExp][] = [
    [{ version: 2, ok: false, exit_code: -1, error_code: "denied", error: "denied" }, /^denied: the user denied the command in nod's window; nothing ran\./],
    [{ version: 2, ok: false, exit_code: -1, error_code: "missing_reason", error: "bad reason" }, /^refused, nothing ran: bad reason\./],
    [{ version: 2, ok: false, exit_code: -1, error_code: "window_unavailable", error: "no window" }, /^nod's approval window could not open, nothing ran: no window/],
    [{ version: 2, ok: false, exit_code: -1, error_code: "version_mismatch", error: "the core is older, run `nod update`" }, /^protocol mismatch: the core is older/],
    [{ version: 2, ok: false, exit_code: 124, output: "part\n", error_code: "timeout", error: "timed out" }, /^timeout: timed out \(exit 124\)\npart$/],
    [{ version: 1, ok: false, exit_code: -1, error: "x" }, /^protocol mismatch: .*Update the core with `nod update`/],
  ];
  for (const [resp, re] of cases) {
    const { core } = fakeCore(resp);
    const { ctx } = makeCtx("tui", true);
    await assert.rejects(() => createExecute("secrets", core)("id", secretParams, undefined, undefined, ctx), (e: any) => re.test(e.message));
  }
});

test("a failing command is a normal result, not a problem", async () => {
  const { core } = fakeCore({ version: 2, ok: false, exit_code: 3, output: "boom\n" });
  const { ctx } = makeCtx("tui", true);
  const out = await createExecute("sudo", core)("id", sudoParams, undefined, undefined, ctx);
  assert.equal(out.content[0].text, "failed (exit 3)\nboom");
});

test("an already-aborted signal runs nothing", async () => {
  const ac = new AbortController();
  ac.abort();
  const { core, log } = fakeCore();
  const { ctx } = makeCtx("rpc", true);
  await assert.rejects(() => createExecute("sudo", core)("id", sudoParams, ac.signal, undefined, ctx), (e: any) => e.message === ABORTED_MESSAGE);
  assert.deepEqual(log, []);
});

test("an abort while the core runs reports the cancellation", async () => {
  const ac = new AbortController();
  const { core } = fakeCore(undefined, new Error("nod core run aborted"));
  const orig = core.runExec;
  core.runExec = async (b: string, r: unknown) => { ac.abort(); return orig(b, r); };
  const { ctx } = makeCtx("tui", true);
  await assert.rejects(() => createExecute("sudo", core)("id", sudoParams, ac.signal, undefined, ctx), (e: any) => e.message === CANCELLED_MESSAGE);
});

test("core failures pass through unchanged", async () => {
  const { core } = fakeCore(undefined, new Error("nod core exec produced no response (exit 1)"));
  const { ctx } = makeCtx("tui", true);
  await assert.rejects(() => createExecute("sudo", core)("id", sudoParams, undefined, undefined, ctx), /no response \(exit 1\)/);
});
