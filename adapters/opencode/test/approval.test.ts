// The cancellation messages the plugin reports (nod's native window is the
// only approval; the plugin makes no OpenCode permission request).

import { test } from "node:test";
import assert from "node:assert/strict";
import * as approval from "../nod/src/approval.js";
import {
  CANCELLED_WHILE_RUNNING_MESSAGE,
  CANCELLED_NOTHING_RAN_MESSAGE,
} from "../nod/src/approval.js";

test("cancellation messages are exact and distinct (running, nothing-ran)", () => {
  assert.equal(
    CANCELLED_WHILE_RUNNING_MESSAGE,
    "Cancelled: the command was stopped while running and may have partially run.",
  );
  assert.equal(
    CANCELLED_NOTHING_RAN_MESSAGE,
    "Cancelled: the session was stopped before the command started; nothing was run.",
  );
});

test("the module no longer exposes any OpenCode permission prompt helper", () => {
  assert.deepEqual(Object.keys(approval).sort(), [
    "CANCELLED_NOTHING_RAN_MESSAGE",
    "CANCELLED_WHILE_RUNNING_MESSAGE",
  ]);
});
