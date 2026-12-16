import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, existsSync, mkdirSync, writeFileSync, rmSync, cpSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const INSTALL = fileURLToPath(new URL("../install.sh", import.meta.url));

// Review R3-001: install.sh is the only producer of the real mcp_config.json.
test("install.sh writes the plugin with the absolute Codex server path and no hook", () => {
  const dir = mkdtempSync(join(tmpdir(), "nod-agy-install-"));
  try {
    execFileSync("sh", [INSTALL], { env: { ...process.env, AGY_PLUGINS_DIR: dir } });
    const dest = join(dir, "nod");
    for (const f of ["plugin.json", "mcp_config.json"]) {
      assert.ok(existsSync(join(dest, f)), f);
    }
    assert.ok(!existsSync(join(dest, "hooks.json")));
    assert.ok(!existsSync(join(dest, "hooks")));
    const cfg = JSON.parse(readFileSync(join(dest, "mcp_config.json"), "utf8"));
    const [server, ...rest] = cfg.mcpServers.nod.args;
    assert.deepEqual(rest, ["--adapter", "antigravity"], "the shared server reports itself as antigravity");
    assert.equal(cfg.mcpServers.nod.command, "node");
    assert.ok(server.startsWith("/") && server.endsWith("/codex/src/server.js"), server);
    assert.ok(existsSync(server), server);
    assert.ok(!JSON.stringify(cfg).includes("__NOD_VERSION__"));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// T8 follow-up: an older install left a force_ask `hooks.json` and a `hooks/`
// directory under the destination plugin dir. Re-running install.sh must remove
// both (only those) so the upgrade does not keep a harness-side prompt alive,
// while the current files are written as usual.
test("install.sh removes a stale hooks.json and hooks/ left by an older install (upgrade path)", () => {
  const dir = mkdtempSync(join(tmpdir(), "nod-agy-upgrade-"));
  try {
    // Pre-populate the destination like an older install would have left it.
    const dest = join(dir, "nod");
    mkdirSync(join(dest, "hooks"), { recursive: true });
    writeFileSync(
      join(dest, "hooks.json"),
      JSON.stringify({ hooks: { PreToolUse: [{ matcher: "mcp__nod__.*", hooks: [{ type: "command", command: "force_ask" }] }] } }, null, 2),
    );
    writeFileSync(join(dest, "hooks", "force_ask.sh"), "#!/bin/sh\nexit 2\n");

    execFileSync("sh", [INSTALL], { env: { ...process.env, AGY_PLUGINS_DIR: dir } });

    // Both stale hook paths are gone ...
    assert.ok(!existsSync(join(dest, "hooks.json")), "stale hooks.json removed");
    assert.ok(!existsSync(join(dest, "hooks")), "stale hooks/ directory removed");
    // ... and the current plugin files are written and up to date.
    const plugin = JSON.parse(readFileSync(join(dest, "plugin.json"), "utf8"));
    assert.equal(plugin.name, "nod");
    assert.ok(plugin.version);
    const cfg = JSON.parse(readFileSync(join(dest, "mcp_config.json"), "utf8"));
    const [server] = cfg.mcpServers.nod.args;
    assert.ok(server.startsWith("/") && server.endsWith("/codex/src/server.js"), server);
    assert.ok(!JSON.stringify(cfg).includes("__NOD_VERSION__"));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

// The published package has no ../codex: install.sh must still work from it,
// running nod-codex pinned to the plugin's own version.
test("install.sh from the published package (no monorepo) pins npx nod-codex to the plugin version", () => {
  const dir = mkdtempSync(join(tmpdir(), "nod-agy-pkg-"));
  try {
    const pkg = join(dir, "package");
    mkdirSync(pkg);
    cpSync(join(dirname(INSTALL), "nod"), join(pkg, "nod"), { recursive: true });
    cpSync(INSTALL, join(pkg, "install.sh"));
    const plugins = join(dir, "plugins");
    execFileSync("sh", [join(pkg, "install.sh")], { env: { ...process.env, AGY_PLUGINS_DIR: plugins } });
    const version = JSON.parse(readFileSync(join(plugins, "nod", "plugin.json"), "utf8")).version;
    const cfg = JSON.parse(readFileSync(join(plugins, "nod", "mcp_config.json"), "utf8"));
    assert.equal(cfg.mcpServers.nod.command, "npx");
    assert.deepEqual(cfg.mcpServers.nod.args, ["-y", `nod-codex@${version}`, "--adapter", "antigravity"]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
