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

test("mcp_config.json template runs the published nod-codex pinned by a version placeholder", () => {
  const c = json("nod/mcp_config.json");
  const s = c.mcpServers.nod;
  assert.equal(s.command, "npx");
  assert.deepEqual(s.args, ["-y", "nod-codex@__NOD_VERSION__", "--adapter", "antigravity"]);
  assert.ok(existsSync(path.join(root, "install.sh")));
});

test("the published files do not depend on the monorepo", () => {
  const files = json("package.json").files;
  assert.deepEqual(files.sort(), ["install.sh", "nod"]);
  assert.ok(!readFileSync(path.join(root, "nod/mcp_config.json"), "utf8").includes("codex/src"));
});

test("shared codex server describes $env: syntax for PowerShell", async () => {
  const { SECRETS_TOOL } = await import("../../codex/src/server.js");
  assert.match(SECRETS_TOOL.description, /\$env:NAME/);
});
