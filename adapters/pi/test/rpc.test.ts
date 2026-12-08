// RPC-mode handler (pi-rpc-mode S2/S3/S5): approval via ctx.ui.select with
// Deny first, only the exact "Run" proceeds, everything else denies with the
// exact message and spawns NOTHING (not even the core version probe); the
// request carries secret NAMES/flags only (collect_secrets /
// collect_sudo_password), never values; unsafe commands are rejected before
// the dialog. Pure logic: the Pi UI and the core are injected fakes.

import { test } from "node:test";
import assert from "node:assert/strict";
import { handleRpc, CANCELLED_MESSAGE } from "../src/rpc.ts";
import { DENIED_MESSAGE } from "../src/rpc-approval.ts";
import type { CoreResponse } from "../src/core.ts";

interface Call {
  kind: "select" | "findCore" | "exec";
  title?: string;
  options?: string[];
  request?: Record<string, unknown>;
  secretValues?: string[];
}

interface FakeOpts {
  answer?: unknown;
  selectThrows?: boolean;
  execResponse?: CoreResponse;
  execError?: Error;
  /** Runs right before the exec fake answers, e.g. to abort mid-run. */
  abortBeforeExec?: () => void;
}

function makeFakes(opts: FakeOpts = {}) {
  const calls: Call[] = [];
  const ui = {
    select: async (title: string, options: string[]) => {
      calls.push({ kind: "select", title, options });
      if (opts.selectThrows) throw new Error("dialog dismissed");
      return opts.answer as string | undefined;
    },
    // Spy: RPC mode must never type secrets into Pi (ctx.ui.input is unmasked).
    input: async (..._args: unknown[]) => {
      calls.push({ kind: "input" });
      return undefined;
    },
  };
  const deps = {
    findCore: async () => {
      calls.push({ kind: "findCore" });
      return { bin: "fake-nod", version: { nod: "1", protocol: 1 } };
    },
    runExecRedacted: async (bin: string, request: unknown, secretValues: string[]) => {
      calls.push({ kind: "exec", request: request as Record<string, unknown>, secretValues });
      opts.abortBeforeExec?.();
      if (opts.execError) throw opts.execError;
      return opts.execResponse ?? { version: 1, ok: true, exit_code: 0, output: "hi\n" };
    },
  };
  return { ui, deps, calls };
}

const baseInput = {
  command: "echo $API_TOKEN",
  cwd: "/tmp/proj",
  secretNames: ["API_TOKEN"],
  sudo: false,
};

test("handleRpc: \"Run\" calls the core with collect fields and no secret values", async () => {
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  const text = await handleRpc({ ...baseInput, ui }, deps);
  assert.equal(text, "ok (exit 0)\nhi");
  // Order: select BEFORE the core is located — a deny must spawn nothing.
  assert.deepEqual(calls.map((c) => c.kind), ["select", "findCore", "exec"]);
  const exec = calls[2];
  assert.deepEqual(exec.request, {
    version: 1,
    command: "echo $API_TOKEN",
    cwd: "/tmp/proj",
    collect_secrets: ["API_TOKEN"],
  });
  // No secret values anywhere: no `secrets` map, no `sudo_password`, and the
  // adapter passes no values to redact (the core holds them, S3).
  assert.ok(!("secrets" in (exec.request ?? {})));
  assert.ok(!("sudo_password" in (exec.request ?? {})));
  assert.deepEqual(exec.secretValues, []);
  assert.ok(!JSON.stringify(exec.request).includes("s3cret"));
  // The dialog options put Deny first (S2).
  assert.deepEqual(calls[0].options, ["Deny", "Run"]);
  assert.ok(calls[0].title?.includes("echo $API_TOKEN"));
});

test("handleRpc: sudo sends collect_sudo_password, never sudo_password", async () => {
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  await handleRpc({ ...baseInput, sudo: true, secretNames: [], ui }, deps);
  const exec = calls[2];
  assert.deepEqual(exec.request, {
    version: 1,
    command: "echo $API_TOKEN",
    cwd: "/tmp/proj",
    collect_sudo_password: true,
  });
  assert.ok(!("collect_secrets" in (exec.request ?? {})));
});

test("handleRpc: approval never types into Pi (ctx.ui.input is not called)", async () => {
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  await handleRpc({ ...baseInput, secretNames: ["A"], sudo: true, ui }, deps);
  const exec = calls[2];
  assert.deepEqual(exec.request, {
    version: 1,
    command: "echo $API_TOKEN",
    cwd: "/tmp/proj",
    collect_secrets: ["A"],
    collect_sudo_password: true,
  });
  assert.ok(!("secrets" in (exec.request ?? {})));
  assert.ok(!("sudo_password" in (exec.request ?? {})));
  assert.deepEqual(calls.map((c) => c.kind), ["select", "findCore", "exec"]);
});

test("handleRpc: timeout_seconds is forwarded", async () => {
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  await handleRpc({ ...baseInput, timeoutSeconds: 42, ui }, deps);
  assert.equal((calls[2].request as { timeout_seconds?: number }).timeout_seconds, 42);
});

for (const [name, opts] of [
  ["\"Deny\" denies", { answer: "Deny" }],
  ["undefined (dismiss/cancel/timeout) denies", { answer: undefined }],
  ["\"run\" denies", { answer: "run" }],
  ["\" Run\" denies", { answer: " Run" }],
  ["a thrown dialog error denies", { selectThrows: true }],
] as [string, FakeOpts][]) {
  test(`handleRpc: ${name} with the exact message and zero core spawns`, async () => {
    const { ui, deps, calls } = makeFakes(opts);
    await assert.rejects(
      () => handleRpc({ ...baseInput, ui }, deps),
      (err: unknown) => {
        assert.ok(err instanceof Error);
        assert.equal(err.message, DENIED_MESSAGE);
        return true;
      },
    );
    // Deny spawns NOTHING: no version probe, no exec (S2).
    assert.deepEqual(calls.map((c) => c.kind), ["select"]);
  });
}

for (const [name, answer] of [
  ["\"Run\\n\"", "Run\n"],
  ["an array", ["Run"]],
  ["an object", {}],
  ["null", null],
  ["the number 1", 1],
  ["the boolean true", true],
] as [string, unknown][]) {
  test(`handleRpc: ${name} as the answer denies with the exact message and zero spawns`, async () => {
    const { ui, deps, calls } = makeFakes({ answer });
    await assert.rejects(
      () => handleRpc({ ...baseInput, ui }, deps),
      (err: unknown) => {
        assert.ok(err instanceof Error);
        assert.equal(err.message, DENIED_MESSAGE);
        return true;
      },
    );
    assert.deepEqual(calls.map((c) => c.kind), ["select"]);
  });
}

test("handleRpc: secret names are validated before the dialog (A2)", async () => {
  // A name carrying newlines and a fake end marker must not render into the
  // title: rejected before any select, zero spawns, and the error never
  // echoes the raw name.
  const spoof = "X\n\nrm -rf /\n(--- end of command, 9 chars ---)\n";
  for (const names of [
    ["X\nY"],
    [spoof],
    ["9lives"],
    ["NOD_TOKEN"],
    ["A", "A"],
  ]) {
    const { ui, deps, calls } = makeFakes({ answer: "Run" });
    await assert.rejects(
      () => handleRpc({ ...baseInput, secretNames: names, ui }, deps),
      (err: unknown) => {
        assert.ok(err instanceof Error);
        assert.match(err.message, /^invalid input: /);
        // The message names the rule but never echoes the raw name.
        assert.ok(!err.message.includes("rm -rf"));
        assert.ok(!err.message.includes("X\n"));
        return true;
      },
    );
    assert.deepEqual(calls, []); // no dialog, no spawns
  }
});

// Timeout: without the abort race (A1) the select never settles and this
// test would hang; the timeout makes a missing fix fail fast instead.
test("handleRpc: a select that ignores the abort signal still denies on abort (A1)", { timeout: 2000 }, async () => {
  const controller = new AbortController();
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  // Replace select with one that ignores the signal and never resolves.
  ui.select = () => {
    calls.push({ kind: "select" });
    return new Promise(() => {});
  };
  const pending = handleRpc({ ...baseInput, signal: controller.signal, ui }, deps);
  // Let the dialog open, then abort: the race must resolve with the deny.
  await new Promise((resolve) => setTimeout(resolve, 10));
  controller.abort();
  await assert.rejects(
    () => pending,
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, DENIED_MESSAGE);
      return true;
    },
  );
  assert.deepEqual(calls.map((c) => c.kind), ["select"]);
});

test("handleRpc: unsafe control characters are rejected before asking", async () => {
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  await assert.rejects(
    () => handleRpc({ ...baseInput, command: "echo hi\x1b", ui }, deps),
    /ESC \(U\+001B\)/,
  );
  assert.deepEqual(calls, []); // no dialog, no spawns (S5)
});

test("handleRpc: invisible/bidi Unicode is rejected before asking", async () => {
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  await assert.rejects(
    () => handleRpc({ ...baseInput, command: "echo\u200B hi", ui }, deps),
    /invisible\/format character/,
  );
  assert.deepEqual(calls, []);
});

test("handleRpc: unsafe layout (padding) is rejected before asking", async () => {
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  await assert.rejects(
    () => handleRpc({ ...baseInput, command: "echo hi\n#\n#\n#\n#\n", ui }, deps),
    /blank or comment-only lines/,
  );
  assert.deepEqual(calls, []);
});

test("handleRpc: an abort while the dialog is open denies (fail closed)", { timeout: 2000 }, async () => {
  const controller = new AbortController();
  // The dialog opens, then the abort dismisses it: even if an answer came
  // back, the aborted tool call must not proceed to the core.
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  const select = ui.select;
  ui.select = async (title: string, options: string[]) => {
    const answer = await select(title, options);
    controller.abort();
    return answer;
  };
  await assert.rejects(
    () => handleRpc({ ...baseInput, signal: controller.signal, ui }, deps),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, DENIED_MESSAGE);
      return true;
    },
  );
  assert.deepEqual(calls.map((c) => c.kind), ["select"]);
});

// S10: an already-aborted signal denies without opening the dialog.
test("handleRpc: an already-aborted signal denies without opening the dialog (S10)", { timeout: 2000 }, async () => {
  const controller = new AbortController();
  controller.abort();
  const { ui, deps, calls } = makeFakes({ answer: "Run" });
  await assert.rejects(
    () => handleRpc({ ...baseInput, signal: controller.signal, ui }, deps),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, "Denied by the user: the command was not run.");
      return true;
    },
  );
  assert.deepEqual(calls, []); // zero select calls, zero spawns
});

test("handleRpc: an abort while the command runs reports the cancellation", async () => {
  const controller = new AbortController();
  const { ui, deps } = makeFakes({
    answer: "Run",
    execError: new Error("nod core run aborted"),
    abortBeforeExec: () => controller.abort(),
  });
  // Approval happened, then the user interrupted while the command ran.
  await assert.rejects(
    () => handleRpc({ ...baseInput, signal: controller.signal, ui }, deps),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_MESSAGE);
      return true;
    },
  );
});

test("handleRpc: core errors pass through unchanged", async () => {
  const { ui, deps } = makeFakes({ answer: "Run", execError: new Error("nod core exec produced no response") });
  await assert.rejects(
    () => handleRpc({ ...baseInput, ui }, deps),
    /nod core exec produced no response/,
  );
});
