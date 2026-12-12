import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import path from "node:path";

const root = fileURLToPath(new URL("../", import.meta.url));
const json = (p) => JSON.parse(readFileSync(path.join(root, p), "utf8"));

test("plugin.json names nod and has a version", () => {
  const p = json("nod/plugin.json");
  assert.equal(p.name, "nod");
  assert.match(p.version, /^\d+\.\d+\.\d+$/);
  assert.ok(p.description);
});

test("no PreToolUse hook is shipped: nod's native window is the only approval (S4)", () => {
  assert.ok(!existsSync(path.join(root, "nod/hooks.json")));
  assert.ok(!existsSync(path.join(root, "nod/hooks")));
});

test("mcp_config.json template starts the codex adapter server", () => {
  const c = json("nod/mcp_config.json");
  const s = c.mcpServers.nod;
  assert.equal(s.command, "node");
  assert.equal(s.args.length, 1);
  assert.ok(s.args[0].includes("__NOD_CODEX_SERVER__"));
  assert.ok(existsSync(path.join(root, "../codex/src/server.js")));
  assert.ok(existsSync(path.join(root, "install.sh")));
});
