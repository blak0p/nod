// The denial message shared by the Pi modal path (S4: Pi's modal is the only
// approval; the select-based RPC approval no longer exists).

import { test } from "node:test";
import assert from "node:assert/strict";
import * as approval from "../src/rpc-approval.ts";

test("DENIED_MESSAGE is the exact spec string", () => {
  assert.equal(approval.DENIED_MESSAGE, "Denied by the user: the command was not run.");
});

test("no select-based approval remains (S4)", () => {
  assert.deepEqual(Object.keys(approval), ["DENIED_MESSAGE"]);
});
