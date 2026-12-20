// Real-core tests only for paths that never reach an approval window
// (`nod version`, a refused reason, a v1 request). Anything that would open
// the approval window uses a fake core, or runs only with NOD_TEST_REAL_WINDOW=1.

import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, writeFileSync, chmodSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { PROTOCOL_VERSION, findCore, runExec } from "../src/core.ts";
import { buildRequest } from "../src/request.ts";

const NOT_FOUND =
  "nod core not found: install it with `cd core && go build -o ~/.local/bin/nod ./cmd/nod` or set NOD_BIN.";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");

let dir: string;
let bin: string;

function fake(name: string, script: string): string {
  const p = join(dir, name);
  writeFileSync(p, `#!/bin/sh\n${script}\n`);
  chmodSync(p, 0o755);
  return p;
}

before(() => {
  dir = mkdtempSync(join(tmpdir(), "nod-core-test-"));
  bin = join(dir, "nod");
  execFileSync("go", ["build", "-o", bin, "./cmd/nod"], { cwd: join(repoRoot, "core") });
});

after(() => {
  rmSync(dir, { recursive: true, force: true });
});

test("the adapter speaks protocol 2", () => {
  assert.equal(PROTOCOL_VERSION, 2);
});

test("findCore: NOD_BIN pointing at a nonexistent path fails with the exact install hint", async () => {
  await assert.rejects(() => findCore({ NOD_BIN: join(dir, "missing") }), (err: unknown) => {
    assert.ok(err instanceof Error);
    assert.equal(err.message, NOT_FOUND);
    return true;
  });
});

test("findCore: detects the real core (nod version, no window) and verifies protocol 2", async () => {
  const found = await findCore({ NOD_BIN: bin });
  assert.equal(found.bin, bin);
  assert.equal(found.version.protocol, 2);
  assert.equal(typeof found.version.nod, "string");
});

test("findCore: an older core says to update the core with nod update", async () => {
  const old = fake("old-nod", `printf '%s\\n' '{"nod":"0.1.0","protocol":1}'`);
  await assert.rejects(() => findCore({ NOD_BIN: old }), (err: unknown) => {
    assert.ok(err instanceof Error);
    assert.match(err.message, /requires protocol 2/);
    assert.match(err.message, /reports protocol 1/);
    assert.match(err.message, /Update the core with `nod update`\./);
    return true;
  });
});

test("findCore: a newer core says to update the adapter through nod setup --agents pi", async () => {
  const newer = fake("newer-nod", `printf '%s\\n' '{"nod":"9.9.9","protocol":3}'`);
  await assert.rejects(() => findCore({ NOD_BIN: newer }), (err: unknown) => {
    assert.ok(err instanceof Error);
    assert.match(err.message, /reports protocol 3/);
    assert.match(err.message, /re-run `nod setup --agents pi`/);
    return true;
  });
});

test("real core: a request without a reason is refused with missing_reason before any window", async () => {
  const req = buildRequest({ command: "echo hi", reason: "", cwd: "/tmp", secretNames: ["TOKEN"] });
  const resp = await runExec(bin, req);
  assert.equal(resp.ok, false);
  assert.equal(resp.error_code, "missing_reason");
  assert.equal(resp.exit_code, -1);
});

test("real core: a v1 request gets version_mismatch before any window", async () => {
  const resp = await runExec(bin, { version: 1, command: "echo hi", secrets: { TOKEN: "x" } });
  assert.equal(resp.ok, false);
  assert.equal(resp.error_code, "version_mismatch");
  assert.match(resp.error ?? "", /protocol mismatch/);
});

test("runExec: parses a fake core response and sends the request on stdin", async () => {
  const echo = fake("echo-nod", `cat >/dev/null\nprintf '%s\\n' '{"version":2,"ok":true,"exit_code":0,"output":"hi\\n"}'`);
  const resp = await runExec(echo, buildRequest({ command: "x", reason: "r", cwd: "/tmp", sudo: true }));
  assert.equal(resp.ok, true);
  assert.equal(resp.output, "hi\n");
});

test("runExec: a fake core that delays its response after reading stdin still parses", async () => {
  // Guards the stdout race: the response must be read only after stdout
  // has ended, not as soon as the child exits.
  const delayed = fake("delayed-nod", `cat >/dev/null\nsleep 0.2\nprintf '%s\\n' '{"version":2,"ok":true,"exit_code":0,"output":"hi\\n"}'`);
  const resp = await runExec(delayed, buildRequest({ command: "x", reason: "r", cwd: "/tmp", sudo: true }));
  assert.equal(resp.ok, true);
  assert.equal(resp.output, "hi\n");
});

test("runExec: a core that never reads stdin still resolves from its response despite a huge payload", async () => {
  // The child exits before the 5 MB stdin is written: the write hits
  // EPIPE, which must be swallowed so the response on stdout still wins.
  const denied = fake("denied-nod", `printf '%s\\n' '{"version":2,"ok":false,"exit_code":-1,"output":"","error":"denied","error_code":"denied"}'`);
  const resp = await runExec(denied, buildRequest({ command: "x".repeat(5_000_000), reason: "r", cwd: "/tmp" }));
  assert.equal(resp.ok, false);
  assert.equal(resp.error_code, "denied");
});

test("runExec: a core that exits 3 without reading stdin rejects with the exit code, not EPIPE", async () => {
  const failing = fake("exit3-nod", `exit 3`);
  await assert.rejects(
    () => runExec(failing, buildRequest({ command: "x".repeat(5_000_000), reason: "r", cwd: "/tmp" })),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, "nod core exec produced no response (exit 3)");
      assert.doesNotMatch(err.message, /EPIPE/i);
      return true;
    },
  );
});

test("runExec: a non-JSON core output is a no-response error that does not echo stderr", async () => {
  const bad = fake("bad-nod", `echo "leaked LEAKME" >&2\nprintf 'not json'\nexit 3`);
  await assert.rejects(() => runExec(bad, { version: 2 }), (err: unknown) => {
    assert.ok(err instanceof Error);
    assert.equal(err.message, "nod core exec produced no response (exit 3)");
    return true;
  });
});

test("runExec: JSON that is not a response is refused", async () => {
  const odd = fake("odd-nod", `cat >/dev/null\nprintf '%s\\n' '{"hello":1}'`);
  await assert.rejects(() => runExec(odd, { version: 2 }), /no valid response/);
});

test("runExec: an aborted signal kills the child and rejects", async () => {
  const slow = fake("slow-nod", "sleep 30");
  const ac = new AbortController();
  const start = Date.now();
  const t = setTimeout(() => ac.abort(), 200);
  try {
    await assert.rejects(() => runExec(slow, { version: 2 }, ac.signal), /abort/i);
  } finally {
    clearTimeout(t);
  }
  assert.ok(Date.now() - start < 10_000);
});

test("runExec: an already-aborted signal rejects without running", async () => {
  const ac = new AbortController();
  ac.abort();
  await assert.rejects(() => runExec(join(dir, "missing"), { version: 2 }, ac.signal), /abort/i);
});

test("runExec: a missing core fails with the exact install hint", async () => {
  await assert.rejects(() => runExec(join(dir, "missing"), { version: 2 }), (err: unknown) => {
    assert.ok(err instanceof Error);
    assert.equal(err.message, NOT_FOUND);
    return true;
  });
});

// Opt-in only: this opens the REAL system approval window and needs a human.
test(
  "real window: an approved secret command runs (NOD_TEST_REAL_WINDOW=1 only)",
  { skip: process.env.NOD_TEST_REAL_WINDOW !== "1" ? "set NOD_TEST_REAL_WINDOW=1 to open the real window" : false },
  async () => {
    const req = buildRequest({ command: "echo hi", reason: "pi adapter real-window test", cwd: tmpdir(), secretNames: ["TOKEN"] });
    const resp = await runExec(bin, req);
    assert.ok(typeof resp.ok === "boolean");
  },
);
