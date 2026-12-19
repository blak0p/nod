// S9: the core window is the only approval. The adapter source has no
// approval or value-collection path of its own and runs no dialog program.

import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import path from "node:path";

const src = fileURLToPath(new URL("../nod/", import.meta.url));
const code = (f) => readFileSync(path.join(src, f), "utf8").replace(/^\s*\/\/.*$/gm, "");

test("S9: no adapter source reaches a system dialog or collects values itself", () => {
  for (const f of readdirSync(src).filter((n) => n.endsWith(".json"))) {
    for (const re of [/zenity|kdialog|pinentry|osascript|systemd-ask-password|askpass/i, /collect_secrets|collect_sudo_password|sudo_password/]) {
      assert.ok(!re.test(code(f)), `${f} has no ${re}`);
    }
  }
});
