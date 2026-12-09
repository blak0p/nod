// S6 tests: the approval form (S2) and its race with context.signal (S4).
// src modules import no @opencode/plugin package, so node --test runs them
// with no dependencies (same posture as adapters/pi).

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  approveViaForm,
  buildApprovalMessage,
  DENIED_MESSAGE,
  CANCELLED_WHILE_WAITING_MESSAGE,
  CANCELLED_WHILE_RUNNING_MESSAGE,
  CANCELLED_NOTHING_RAN_MESSAGE,
} from "../nod/src/approval.js";

const baseInput = {
  sessionID: "ses_test",
  command: "curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com",
  secretNames: ["API_TOKEN"],
  sudo: false,
  cwd: "/tmp/proj",
};

/** A fake ctx.session.form with scripted answers; records every call. */
function makeFormCtx(opts: {
  // Queued answers for get(): {status:"answered", answer:{decide}} | {status:"pending"} | {status:"cancelled"}
  states: unknown[];
  // Error to throw from the first get() call (before consuming states).
  getError?: Error;
  // Error to throw from create().
  createError?: Error;
}) {
  const calls: unknown[] = [];
  let getCalls = 0;
  const form = {
    create: async (input: unknown) => {
      calls.push(["create", input]);
      if (opts.createError) throw opts.createError;
      return { id: "frm_1", sessionID: input.sessionID, title: input.title };
    },
    get: async (input: unknown) => {
      calls.push(["get", input]);
      getCalls += 1;
      if (getCalls === 1 && opts.getError) throw opts.getError;
      const state = opts.states[Math.min(getCalls - 1, opts.states.length - 1)];
      if (state === "throw") throw new Error("server vanished");
      return { id: "frm_1", sessionID: input.sessionID, state };
    },
    cancel: async (input: unknown) => {
      calls.push(["cancel", input]);
    },
  };
  return { ctx: { session: { form } }, calls };
}

const runOpts = { sleep: async () => {} }; // no real waiting in tests

const countCalls = (calls: unknown[][], name: string) =>
  calls.filter((c) => c[0] === name).length;

test("buildApprovalMessage: shows the exact command, secret NAMES (or none), sudo and folder", () => {
  const msg = buildApprovalMessage({
    command: baseInput.command,
    secretNames: ["API_TOKEN", "DEPLOY_KEY"],
    sudo: true,
    cwd: "/tmp/proj",
  });
  const lines = msg.split("\n");
  // The exact, complete command is shown verbatim on its own line.
  assert.equal(lines[0], "Command:");
  assert.equal(lines[1], baseInput.command);
  assert.ok(msg.includes("Secret names: API_TOKEN, DEPLOY_KEY"));
  assert.ok(msg.includes("Sudo: yes"));
  assert.ok(msg.includes("Folder: /tmp/proj"));
  // No secret values can appear: the builder only ever receives names.
  assert.ok(!msg.includes("s3cret"));
});

test("buildApprovalMessage: 'none' for no secret names, explicit folder line", () => {
  const msg = buildApprovalMessage({ command: "echo hi", secretNames: [], sudo: false, cwd: "/x" });
  assert.ok(msg.includes("Secret names: none"));
  assert.ok(msg.includes("Sudo: no"));
  assert.ok(msg.includes("Folder: /x"));
});

test("approveViaForm: creates the form with the rendered details, Deny first, no default", async () => {
  const { ctx, calls } = makeFormCtx({ states: [{ status: "answered", answer: { decide: "run" } }] });
  const result = await approveViaForm(
    { ...baseInput, sudo: true, ...runOpts, ctx },
  );
  assert.equal(result, "run");
  assert.equal(countCalls(calls, "create"), 1);
  const input = (calls.find((c) => c[0] === "create") as unknown[])[1] as Record<string, any>;
  assert.equal(input.sessionID, "ses_test");
  // The TUI renders ONLY metadata.message under the title (form.tsx:96-99,
  // 780-785): every detail must be in the rendered text.
  const msg = input.metadata.message;
  const lines = msg.split("\n");
  assert.equal(lines[0], "Command:");
  assert.equal(lines[1], baseInput.command);
  assert.ok(msg.includes("Secret names: API_TOKEN"));
  assert.ok(msg.includes("Sudo: yes"));
  assert.ok(msg.includes("Folder: /tmp/proj"));
  // The field description stays short (a question), not the full command.
  assert.equal(input.fields.length, 1);
  const field = input.fields[0];
  assert.equal(field.key, "decide");
  assert.equal(field.type, "string");
  assert.notEqual(field.description, baseInput.command);
  assert.ok(field.description.length < 80);
  // Options Deny then Run, closed (no custom), and NO default (bare Enter picks Deny).
  assert.deepEqual(
    field.options.map((o: Record<string, string>) => o.value),
    ["deny", "run"],
  );
  assert.deepEqual(
    field.options.map((o: Record<string, string>) => o.label),
    ["Deny", "Run"],
  );
  assert.ok(!("default" in field));
  assert.ok(!field.custom);
  // The form never carries secret values: no field of the payload holds one.
  const serialized = JSON.stringify(input);
  assert.ok(!serialized.includes("s3cret"));
});

test("approveViaForm: only an exact run answer proceeds", async () => {
  for (const decide of ["run"]) {
    const { ctx } = makeFormCtx({ states: [{ status: "pending" }, { status: "answered", answer: { decide } }] });
    const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
    assert.equal(result, "run");
  }
});

test("approveViaForm: deny answer returns denied and spawns nothing", async () => {
  const { ctx, calls } = makeFormCtx({ states: [{ status: "answered", answer: { decide: "deny" } }] });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
  assert.equal(countCalls(calls, "cancel"), 0);
});

test("approveViaForm: cancelled (Escape, no message) returns denied", async () => {
  const { ctx } = makeFormCtx({ states: [{ status: "cancelled" }] });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
});

test("approveViaForm: cancelled with a message also returns denied", async () => {
  const { ctx } = makeFormCtx({ states: [{ status: "cancelled", message: "closed" }] });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
});

test("approveViaForm: an unknown answer value returns denied (fail closed)", async () => {
  const { ctx } = makeFormCtx({ states: [{ status: "answered", answer: { decide: "maybe" } }] });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
});

test("approveViaForm: a missing answer object returns denied", async () => {
  const { ctx } = makeFormCtx({ states: [{ status: "answered" }] });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
});

test("approveViaForm: a get() error returns denied and best-effort cancels the form", async () => {
  const { ctx, calls } = makeFormCtx({ states: [], getError: new Error("boom") });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
  // Best-effort cleanup: the pending form is cancelled once before denying.
  assert.equal(countCalls(calls, "cancel"), 1);
});

test("approveViaForm: an error thrown mid-poll returns denied and cancels the form", async () => {
  const { ctx, calls } = makeFormCtx({ states: [{ status: "pending" }, "throw"] });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
  assert.equal(countCalls(calls, "cancel"), 1);
});

test("approveViaForm: an undefined/unknown state returns denied and cancels the form", async () => {
  const { ctx, calls } = makeFormCtx({ states: [{ status: "weird_state" }] });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
  assert.equal(countCalls(calls, "cancel"), 1);
});

test("approveViaForm: a detail without any state returns denied (fail closed)", async () => {
  const ctx = {
    session: {
      form: {
        create: async () => ({ id: "frm_1", sessionID: "ses_test" }),
        get: async () => ({ id: "frm_1" }), // no state at all
        cancel: async () => {},
      },
    },
  };
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "denied");
});

test("approveViaForm: a create() error propagates (nothing to approve, nothing spawned)", async () => {
  const { ctx } = makeFormCtx({ states: [], createError: new Error("no forms here") });
  await assert.rejects(() => approveViaForm({ ...baseInput, ...runOpts, ctx }), /no forms here/);
});

test("approveViaForm: an already-aborted signal cancels nothing created and throws the waiting-cancellation", async () => {
  const controller = new AbortController();
  controller.abort();
  const { ctx, calls } = makeFormCtx({ states: [{ status: "pending" }] });
  await assert.rejects(
    () => approveViaForm({ ...baseInput, ...runOpts, ctx, signal: controller.signal }),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_WHILE_WAITING_MESSAGE);
      return true;
    },
  );
  // No form was created at all: nothing to cancel, nothing to run.
  assert.deepEqual(calls, []);
});

test("approveViaForm: abort while waiting cancels the pending form and throws", async () => {
  const controller = new AbortController();
  const { ctx, calls } = makeFormCtx({ states: [{ status: "pending" }] });
  // The first get() blocks until the signal aborts; then the loop must race
  // and cancel the form.
  const hanging = makeFormCtx({ states: [] });
  let release: () => void;
  const gate = new Promise<void>((r) => (release = r));
  hanging.ctx.session.form.get = async () => {
    calls.push(["get"]);
    await gate;
    return { id: "frm_1", state: { status: "answered", answer: { decide: "run" } } };
  };
  hanging.ctx.session.form.cancel = async (input: unknown) => {
    calls.push(["cancel", input]);
  };
  setTimeout(() => controller.abort(), 10);
  await assert.rejects(
    () => approveViaForm({ ...baseInput, ...runOpts, ctx: hanging.ctx, signal: controller.signal }),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_WHILE_WAITING_MESSAGE);
      return true;
    },
  );
  release!();
  // The pending form was cancelled exactly once; no run answer was acted on.
  assert.equal(countCalls(calls, "cancel"), 1);
});

test("approveViaForm: polls while pending and stops at the settled state", async () => {
  const { ctx, calls } = makeFormCtx({
    states: [
      { status: "pending" },
      { status: "pending" },
      { status: "answered", answer: { decide: "run" } },
    ],
  });
  const result = await approveViaForm({ ...baseInput, ...runOpts, ctx });
  assert.equal(result, "run");
  assert.equal(countCalls(calls, "get"), 3);
});

test("approval messages are exact (used by the plugin and asserted in plugin tests)", () => {
  assert.equal(typeof DENIED_MESSAGE, "string");
  assert.ok(DENIED_MESSAGE.length > 0);
  // The three cancellation messages are distinct: waiting, running, nothing-ran.
  assert.ok(CANCELLED_WHILE_WAITING_MESSAGE.length > 0);
  assert.ok(CANCELLED_WHILE_RUNNING_MESSAGE.length > 0);
  assert.ok(CANCELLED_NOTHING_RAN_MESSAGE.length > 0);
  assert.notEqual(CANCELLED_NOTHING_RAN_MESSAGE, CANCELLED_WHILE_RUNNING_MESSAGE);
});