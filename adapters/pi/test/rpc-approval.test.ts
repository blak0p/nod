// RPC-mode approval pieces (pi-rpc-mode S2): the ctx.ui.select title holds the
// approval metadata FIRST and the exact, complete command after it (never
// truncated); only the exact answer "Run" approves; Deny is the first option
// so a bare first-pick never approves.

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  buildRpcApprovalTitle,
  isApproved,
  RPC_APPROVAL_OPTIONS,
  DENIED_MESSAGE,
} from "../src/rpc-approval.ts";

test("RPC_APPROVAL_OPTIONS: Deny is first so Enter/first pick never approves", () => {
  assert.deepEqual(RPC_APPROVAL_OPTIONS, ["Deny", "Run"]);
});

test("DENIED_MESSAGE is the exact spec string", () => {
  assert.equal(DENIED_MESSAGE, "Denied by the user: the command was not run.");
});

test("isApproved: only the exact string \"Run\" approves", () => {
  assert.equal(isApproved("Run"), true);
  // Every non-exact value denies (S2): case/whitespace variants, dismiss,
  // free text, and non-string answers.
  const denials: unknown[] = ["run", " Run", "Run ", "Run\n", "Deny", "", "y", "yes", 1, null, undefined, {}, ["Run"]];
  for (const answer of denials) {
    assert.equal(isApproved(answer), false, `expected deny for ${JSON.stringify(answer)}`);
  }
});

test("buildRpcApprovalTitle: metadata comes before the command", () => {
  const title = buildRpcApprovalTitle({
    command: "echo $API_TOKEN",
    cwd: "/tmp/proj",
    secretNames: ["API_TOKEN"],
    sudo: false,
  });
  const cwdIdx = title.indexOf("cwd:");
  const secretsIdx = title.indexOf("secrets:");
  const sudoIdx = title.indexOf("sudo:");
  const commandIdx = title.indexOf("echo $API_TOKEN");
  assert.ok(cwdIdx !== -1 && secretsIdx !== -1 && sudoIdx !== -1 && commandIdx !== -1);
  assert.ok(cwdIdx < commandIdx, "cwd must be rendered before the command");
  assert.ok(secretsIdx < commandIdx, "secret names must be rendered before the command");
  assert.ok(sudoIdx < commandIdx, "sudo flag must be rendered before the command");
  assert.match(title, /secrets: API_TOKEN/);
  assert.match(title, /sudo: no/);
  // End marker so any truncation is visible; it counts the command chars.
  assert.ok(title.includes("(--- end of command, 15 chars ---)"));
  assert.ok(title.indexOf("(--- end of command,") > commandIdx);
});

test("buildRpcApprovalTitle: the full long command is present, never truncated", () => {
  const long = `bash -c '${"x".repeat(300)}' && echo ${"END".repeat(50)}`;
  const title = buildRpcApprovalTitle({
    command: long,
    cwd: "/tmp",
    secretNames: [],
    sudo: false,
  });
  assert.ok(title.includes(long), "the complete command text must appear verbatim");
  assert.match(title, /secrets: none/);
});

test("buildRpcApprovalTitle: a multi-line command keeps every line", () => {
  const multi = "line one\nline two\n\nline four";
  const title = buildRpcApprovalTitle({
    command: multi,
    cwd: "/tmp",
    secretNames: ["A", "B"],
    sudo: true,
  });
  assert.ok(title.includes(multi), "the exact multi-line command must appear verbatim");
  assert.match(title, /secrets: A, B/);
  assert.match(title, /sudo: yes/);
});

test("buildRpcApprovalTitle: sudo warning when the command carries a sudo token but the flag is false", () => {
  const title = buildRpcApprovalTitle({
    command: "sudo whoami",
    cwd: "/tmp",
    secretNames: [],
    sudo: false,
  });
  assert.match(title, /sudo: no/);
  assert.match(title, /WARNING/);
  assert.ok(title.indexOf("WARNING") < title.indexOf("sudo whoami"));
});