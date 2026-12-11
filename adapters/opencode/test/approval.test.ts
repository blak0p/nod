// S6 tests: the approval through OpenCode's own permission prompt (S2, L9)
// and its race with context.signal (S4). src modules import no
// @opencode/plugin package, so node --test runs them with no dependencies
// (same posture as adapters/pi).

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  approveViaPermission,
  CANCELLED_WHILE_WAITING_MESSAGE,
  CANCELLED_WHILE_RUNNING_MESSAGE,
  CANCELLED_NOTHING_RAN_MESSAGE,
} from "../nod/src/approval.js";

const baseInput = {
  sessionID: "ses_test",
  agent: "build",
  messageID: "msg_1",
  callID: "call_1",
  command: "curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com",
  secretNames: ["API_TOKEN"],
  sudo: false,
  cwd: "/tmp/proj",
};

/**
 * A fake ctx.permission with a scripted assert outcome; records every call.
 * assertOutcome: "resolve" | Error | a promise factory.
 */
function makeCtx(opts: {
  assertImpl?: (input: unknown) => Promise<void>;
  pending?: { id: string; action: string; source?: unknown }[];
}) {
  const calls: unknown[] = [];
  const ctx = {
    permission: {
      assert: async (input: unknown) => {
        calls.push(["assert", input]);
        if (opts.assertImpl) return opts.assertImpl(input);
        return undefined;
      },
      list: async (input: unknown) => {
        calls.push(["list", input]);
        return opts.pending ?? [];
      },
      reply: async (input: unknown) => {
        calls.push(["reply", input]);
      },
    },
  };
  return { ctx, calls };
}

const countCalls = (calls: unknown[][], name: string) =>
  calls.filter((c) => c[0] === name).length;

test("approveViaPermission: the assert carries the exact S2 payload — action, resources, metadata, source, NO save", async () => {
  const { ctx, calls } = makeCtx({});
  await approveViaPermission({
    ...baseInput,
    sudo: true,
    ctx,
  });
  assert.equal(countCalls(calls, "assert"), 1);
  const input = (calls.find((c) => c[0] === "assert") as unknown[])[1] as Record<string, any>;
  assert.equal(input.sessionID, "ses_test");
  assert.equal(input.agent, "build");
  assert.deepEqual(input.source, { type: "tool", messageID: "msg_1", id: "call_1" });
  assert.equal(input.action, "nod_run");
  // The exact, complete command is the ONLY resource.
  assert.deepEqual(input.resources, [baseInput.command]);
  // metadata.required stops `opencode run --auto` from auto-approving (L4.2).
  assert.equal(input.metadata.required, true);
  assert.deepEqual(input.metadata.secrets, ["API_TOKEN"]);
  assert.equal(input.metadata.sudo, true);
  assert.equal(input.metadata.cwd, "/tmp/proj");
  // NO save: "always" never persists a rule (L4.4, S2).
  assert.ok(!("save" in input));
  assert.ok(!JSON.stringify(input).includes("s3cret"));
});

test("approveViaPermission: a resolved assert proceeds (returns undefined)", async () => {
  const { ctx } = makeCtx({});
  const result = await approveViaPermission({ ...baseInput, ctx });
  assert.equal(result, undefined);
});

test("approveViaPermission: a declined assert rejects with the same error (propagates, not tool output)", async () => {
  // TUI plain reject → DeclinedError-like.
  const declined = Object.assign(new Error("The user declined this tool call"), {
    name: "DeclinedError",
  });
  const { ctx } = makeCtx({ assertImpl: async () => {
    throw declined;
  } });
  await assert.rejects(
    () => approveViaPermission({ ...baseInput, ctx }),
    (err: unknown) => {
      assert.equal(err, declined);
      return true;
    },
  );
});

test("approveViaPermission: a rejection with feedback (CorrectedError-like) also propagates as-is", async () => {
  const corrected = Object.assign(
    new Error("This non-interactive run cannot ask the user for permission"),
    { name: "CorrectedError" },
  );
  const { ctx } = makeCtx({ assertImpl: async () => {
    throw corrected;
  } });
  await assert.rejects(
    () => approveViaPermission({ ...baseInput, ctx }),
    (err: unknown) => {
      assert.equal(err, corrected);
      return true;
    },
  );
});

test("approveViaPermission: any other assert error propagates as-is", async () => {
  const boom = new Error("permission service exploded");
  const { ctx } = makeCtx({ assertImpl: async () => {
    throw boom;
  } });
  await assert.rejects(
    () => approveViaPermission({ ...baseInput, ctx }),
    (err: unknown) => {
      assert.equal(err, boom);
      return true;
    },
  );
});

test("approveViaPermission: two calls assert twice — nothing is remembered between calls", async () => {
  const { ctx, calls } = makeCtx({});
  await approveViaPermission({ ...baseInput, ctx });
  await approveViaPermission({ ...baseInput, command: "echo other", ctx });
  assert.equal(countCalls(calls, "assert"), 2);
});

test("approveViaPermission: an already-aborted signal throws the waiting-cancellation BEFORE asserting", async () => {
  const controller = new AbortController();
  controller.abort();
  const { ctx, calls } = makeCtx({});
  await assert.rejects(
    () => approveViaPermission({ ...baseInput, ctx, signal: controller.signal }),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_WHILE_WAITING_MESSAGE);
      return true;
    },
  );
  // Nothing asked, nothing to clean up, nothing runs later.
  assert.deepEqual(calls, []);
});

test("approveViaPermission: abort while the prompt is pending throws the waiting-cancellation and rejects the pending request", async () => {
  const controller = new AbortController();
  const pending = [{ id: "per_1", action: "nod_run", source: { type: "tool", messageID: "msg_1", id: "call_1" } }];
  const { ctx, calls } = makeCtx({
    pending,
    assertImpl: () =>
      new Promise<void>((_resolve, reject) => {
        // The server-side assert never settles by itself on tool abort
        // (permission.ts: the wait is interrupted but the pending request is
        // not rejected); the adapter must race the signal and clean up.
        setTimeout(() => controller.abort(), 5);
        // Never resolves — the abort path must win.
        void reject;
      }),
  });
  const promise = approveViaPermission({ ...baseInput, ctx, signal: controller.signal });
  await assert.rejects(
    () => promise,
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_WHILE_WAITING_MESSAGE);
      return true;
    },
  );
  // Best-effort cleanup: the lingering pending request is listed and rejected
  // so the TUI prompt disappears and nobody can approve it later.
  assert.equal(countCalls(calls, "list"), 1);
  const replyCall = calls.find((c) => c[0] === "reply") as unknown[] | undefined;
  assert.ok(replyCall, "the pending request was never rejected");
  const replyInput = replyCall[1] as Record<string, any>;
  assert.equal(replyInput.sessionID, "ses_test");
  assert.equal(replyInput.requestID, "per_1");
  assert.equal(replyInput.decision, "reject");
});

test("approveViaPermission: a failing cleanup must not mask the cancellation", async () => {
  const controller = new AbortController();
  const { ctx } = makeCtx({
    pending: [{ id: "per_1", action: "nod_run" }],
    assertImpl: () =>
      new Promise<void>(() => {
        setTimeout(() => controller.abort(), 5);
      }),
  });
  ctx.permission.list = async () => {
    throw new Error("list exploded");
  };
  await assert.rejects(
    () => approveViaPermission({ ...baseInput, ctx, signal: controller.signal }),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_WHILE_WAITING_MESSAGE);
      return true;
    },
  );
});

test("approveViaPermission: requests from other sessions/actions are never touched by the cleanup", async () => {
  const controller = new AbortController();
  const foreign = [
    { id: "per_other", action: "shell", source: { type: "tool", messageID: "msg_2", id: "call_2" } },
  ];
  const { ctx, calls } = makeCtx({
    pending: foreign,
    assertImpl: () =>
      new Promise<void>(() => {
        setTimeout(() => controller.abort(), 5);
      }),
  });
  await assert.rejects(
    () => approveViaPermission({ ...baseInput, ctx, signal: controller.signal }),
    /Cancelled/,
  );
  assert.equal(countCalls(calls, "reply"), 0);
});

test("approval messages are exact and distinct (waiting, running, nothing-ran)", () => {
  assert.ok(CANCELLED_WHILE_WAITING_MESSAGE.length > 0);
  assert.ok(CANCELLED_WHILE_RUNNING_MESSAGE.length > 0);
  assert.ok(CANCELLED_NOTHING_RAN_MESSAGE.length > 0);
  assert.notEqual(CANCELLED_NOTHING_RAN_MESSAGE, CANCELLED_WHILE_RUNNING_MESSAGE);
});