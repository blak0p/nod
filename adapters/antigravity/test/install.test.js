import { test } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, existsSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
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
    const [server] = cfg.mcpServers.nod.args;
    assert.ok(server.startsWith("/") && server.endsWith("/codex/src/server.js"), server);
    assert.ok(existsSync(server), server);
    assert.ok(!JSON.stringify(cfg).includes("__NOD_CODEX_SERVER__"));
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
