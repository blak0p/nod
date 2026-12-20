// Mode gate (pi-rpc-mode S1/S4): the tool runs in tui and rpc with a UI, and
// refuses everywhere else (print/json modes, contexts without UI/subagents).

import { test } from "node:test";
import assert from "node:assert/strict";
import { modeAllowsTool } from "../src/mode.ts";

test("modeAllowsTool: tui and rpc with a UI are allowed", () => {
  assert.equal(modeAllowsTool(true, "tui"), true);
  assert.equal(modeAllowsTool(true, "rpc"), true);
});

test("modeAllowsTool: print/json modes refuse even with a UI", () => {
  assert.equal(modeAllowsTool(true, "print"), false);
  assert.equal(modeAllowsTool(true, "json"), false);
});

test("modeAllowsTool: contexts without UI always refuse", () => {
  assert.equal(modeAllowsTool(false, "tui"), false);
  assert.equal(modeAllowsTool(false, "rpc"), false);
  assert.equal(modeAllowsTool(false, "print"), false);
  assert.equal(modeAllowsTool(false, "json"), false);
});

test("modeAllowsTool: unknown modes refuse (fail closed)", () => {
  assert.equal(modeAllowsTool(true, "wat" as "tui"), false);
  assert.equal(modeAllowsTool(true, undefined as unknown as "tui"), false);
});

test("no approval UI modules remain in the adapter (S9)", async () => {
  const { existsSync } = await import("node:fs");
  for (const f of ["approval-modal", "masked-input", "keys", "rpc-approval", "rpc"]) {
    assert.equal(existsSync(new URL(`../src/${f}.ts`, import.meta.url)), false, `${f}.ts must be gone`);
  }
});
