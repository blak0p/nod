// S9: nod's core window is the only approval, in the TUI and in RPC mode. The
// adapter has no approval UI, value collection or dialog program of its own.

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import path from "node:path";

const src = fileURLToPath(new URL("../src/", import.meta.url));
const code = (f: string) => readFileSync(path.join(src, f), "utf8").replace(/^\s*(\/\/|\*|\/\*).*$/gm, "");

test("S9: no adapter source draws an approval, collects values or runs a dialog program", () => {
  for (const f of readdirSync(src).filter((n) => n.endsWith(".ts"))) {
    for (const re of [/zenity|kdialog|pinentry|osascript|systemd-ask-password|askpass/i, /ctx\.ui\b|\.ui\.(select|confirm|input|custom|editor)\b/, /extension_ui_request|rpc-approval/]) {
      assert.ok(!re.test(code(f)), `${f} has no ${re}`);
    }
  }
});
