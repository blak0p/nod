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

test("hooks.json: PreToolUse, matcher limited to calls that can be nod, runs the shipped script", () => {
  const h = json("nod/hooks.json");
  const groups = Object.values(h).flatMap((e) => e.PreToolUse ?? []);
  assert.equal(groups.length, 1);
  // Not ".*": agy treats the hook's answer as a decision for every matched tool,
  // so the hook only runs for calls that can be nod (review R1-001).
  assert.equal(groups[0].matcher, "call_mcp_tool|mcp_nod_.*|.*nod_run.*");
  const hook = groups[0].hooks[0];
  assert.equal(hook.type, "command");
  const m = /^node (\.\/\S+)$/.exec(hook.command);
  assert.ok(m, hook.command);
  assert.ok(existsSync(path.join(root, "nod", m[1])));
  assert.ok(hook.timeout > 0);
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
