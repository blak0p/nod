// RPC-mode handler (S1/S4): no Pi-side approval at all — the request carries
// secret NAMES/flags only (collect_secrets / collect_sudo_password) and the
// core's native window is the only Run/Deny. Unsafe commands are rejected
// before anything is spawned. Pure logic: the core is an injected fake.

import { test } from "node:test";
import assert from "node:assert/strict";
import { handleRpc, CANCELLED_MESSAGE } from "../src/rpc.ts";
import { DENIED_MESSAGE } from "../src/rpc-approval.ts";
import type { CoreResponse } from "../src/core.ts";

function makeFakes(opts: { execResponse?: CoreResponse; execError?: Error; abortBeforeExec?: () => void } = {}) {
  const calls: { kind: string; request?: Record<string, unknown>; secretValues?: string[] }[] = [];
  const deps = {
    findCore: async () => {
      calls.push({ kind: "findCore" });
      return { bin: "fake-nod", version: { nod: "1", protocol: 1 } };
    },
    runExecRedacted: async (_bin: string, request: unknown, secretValues: string[]) => {
      calls.push({ kind: "exec", request: request as Record<string, unknown>, secretValues });
      opts.abortBeforeExec?.();
      if (opts.execError) throw opts.execError;
      return opts.execResponse ?? { version: 1, ok: true, exit_code: 0, output: "hi\n" };
    },
  };
  return { deps, calls };
}

const baseInput = { command: "echo $API_TOKEN", cwd: "/tmp/proj", secretNames: ["API_TOKEN"], sudo: false };

test("handleRpc: secrets send collect_secrets with names and no values", async () => {
  const { deps, calls } = makeFakes();
  const text = await handleRpc(baseInput, deps);
  assert.equal(text, "ok (exit 0)\nhi");
  assert.deepEqual(calls.map((c) => c.kind), ["findCore", "exec"]);
  assert.deepEqual(calls[1].request, { version: 1, command: "echo $API_TOKEN", cwd: "/tmp/proj", collect_secrets: ["API_TOKEN"] });
  assert.deepEqual(calls[1].secretValues, []);
});

test("handleRpc: sudo sends collect_sudo_password, never sudo_password", async () => {
  const { deps, calls } = makeFakes();
  await handleRpc({ ...baseInput, sudo: true, secretNames: [] }, deps);
  assert.deepEqual(calls[1].request, { version: 1, command: "echo $API_TOKEN", cwd: "/tmp/proj", collect_sudo_password: true });
});

test("handleRpc: timeout_seconds is forwarded", async () => {
  const { deps, calls } = makeFakes();
  await handleRpc({ ...baseInput, timeoutSeconds: 42 }, deps);
  assert.equal((calls[1].request as { timeout_seconds?: number }).timeout_seconds, 42);
});

test("handleRpc: a core refusal (Deny in the core window) is returned as the result text", async () => {
  const { deps } = makeFakes({ execResponse: { version: 1, ok: false, exit_code: -1, output: "", error: "denied by the user" } });
  assert.equal(await handleRpc(baseInput, deps), "error: denied by the user");
});

test("handleRpc: secret names are validated before anything spawns", async () => {
  const spoof = "X\n\nrm -rf /\n(--- end of command, 9 chars ---)\n";
  for (const names of [["X\nY"], [spoof], ["9lives"], ["NOD_TOKEN"], ["A", "A"]]) {
    const { deps, calls } = makeFakes();
    await assert.rejects(
      () => handleRpc({ ...baseInput, secretNames: names }, deps),
      (err: unknown) => {
        assert.ok(err instanceof Error);
        assert.match(err.message, /^invalid input: /);
        assert.ok(!err.message.includes("rm -rf"));
        return true;
      },
    );
    assert.deepEqual(calls, []);
  }
});

for (const [name, command, re] of [
  ["unsafe control characters", "echo hi\x1b", /ESC \(U\+001B\)/],
  ["invisible/bidi Unicode", "echo\u200B hi", /invisible\/format character/],
  ["unsafe layout (padding)", "echo hi\n#\n#\n#\n#\n", /blank or comment-only lines/],
] as [string, string, RegExp][]) {
  test(`handleRpc: ${name} are rejected before spawning`, async () => {
    const { deps, calls } = makeFakes();
    await assert.rejects(() => handleRpc({ ...baseInput, command }, deps), re);
    assert.deepEqual(calls, []);
  });
}

test("handleRpc: an abort while the command runs reports the cancellation", async () => {
  const controller = new AbortController();
  const { deps } = makeFakes({ execError: new Error("nod core run aborted"), abortBeforeExec: () => controller.abort() });
  await assert.rejects(
    () => handleRpc({ ...baseInput, signal: controller.signal }, deps),
    (err: unknown) => err instanceof Error && err.message === CANCELLED_MESSAGE,
  );
});

// T8 follow-up: the pre-aborted signal path (restored test) — an already
// aborted call denies with DENIED_MESSAGE before the core probe, spawning
// nothing.
test("handleRpc: an already-aborted signal denies without spawning (S10)", { timeout: 2000 }, async () => {
  const controller = new AbortController();
  controller.abort();
  const { deps, calls } = makeFakes();
  await assert.rejects(
    () => handleRpc({ ...baseInput, signal: controller.signal }, deps),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, DENIED_MESSAGE);
      return true;
    },
  );
  assert.deepEqual(calls, [], "neither the core probe nor exec runs");
});

test("handleRpc: core errors pass through unchanged", async () => {
  const { deps } = makeFakes({ execError: new Error("nod core exec produced no response") });
  await assert.rejects(() => handleRpc(baseInput, deps), /nod core exec produced no response/);
});
