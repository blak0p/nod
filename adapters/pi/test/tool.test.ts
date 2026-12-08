// Tool-execute level tests (pi-rpc-mode S11): build the nod_run execute
// (createExecute) and call it with
// fake contexts. src/tool.ts imports no Pi package, so no dependency is needed.

import { test } from "node:test";
import assert from "node:assert/strict";
import { createExecute, NO_UI_MESSAGE } from "../src/tool.ts";
import { DENIED_MESSAGE } from "../src/rpc-approval.ts";


// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Execute = (...args: any[]) => Promise<unknown>;

function loadTool(): Execute {
  // The TUI path's pi-tui functions are never reached by these tests.
  const unused = () => { throw new Error("pi-tui function must not be called"); };
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  return createExecute({ decodeKittyPrintable: unused, isKeyRelease: unused, parseKey: unused, truncateToWidth: unused, visibleWidth: unused, wrapTextWithAnsi: unused } as any);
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
const noUiError = (err: unknown) => {
  assert.ok(err instanceof Error);
  assert.equal(err.message, NO_UI_MESSAGE);
  return true;
};

for (const [mode, hasUI] of [["print", true], ["json", true], ["rpc", false], ["tui", false]] as const) {
  test(`nod_run execute: mode ${mode} hasUI ${hasUI} refuses and touches no UI`, { timeout: 5000 }, async () => {
    const execute = loadTool();
    const { ctx, calls } = makeCtx(mode, hasUI, "Run");
    await assert.rejects(() => execute("id", params, undefined, undefined, ctx), noUiError);
    assert.deepEqual(calls, []);
  });
}

test("nod_run execute: rpc mode asks through select and Deny gives the exact message", { timeout: 5000 }, async () => {
  const execute = loadTool();
  const { ctx, calls } = makeCtx("rpc", true, "Deny");
  await assert.rejects(
    () => execute("id", params, undefined, undefined, ctx),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, DENIED_MESSAGE);
      return true;
    },
  );
  assert.deepEqual(calls, ["select"]);
});

test("nod_run execute: tui mode never calls select (takes the TUI path)", { timeout: 5000 }, async () => {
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
