import { test, before, after } from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdtempSync, writeFileSync, chmodSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { findCore, runExec } from "../src/core.ts";
import { runExecRedacted } from "../src/request.ts";

// The exact string required by the spec (broker-v1.md, T4 detail step 3).
const NOT_FOUND =
  "nod core not found: install it with `cd core && go build -o ~/.local/bin/nod ./cmd/nod` or set NOD_BIN.";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..", "..");

let dir: string;
let bin: string;

before(() => {
  dir = mkdtempSync(join(tmpdir(), "nod-core-test-"));
  bin = join(dir, "nod");
  // The go module lives at core/ (module nod/core), so build from there.
  execFileSync("go", ["build", "-o", bin, "./cmd/nod"], { cwd: join(repoRoot, "core") });
});

after(() => {
  rmSync(dir, { recursive: true, force: true });
});

test("findCore: NOD_BIN pointing at a nonexistent path fails with the exact install hint", async () => {
  await assert.rejects(
    () => findCore({ NOD_BIN: join(dir, "missing") }),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, NOT_FOUND);
      return true;
    },
  );
});

test("findCore: detects a real core and verifies protocol 1", async () => {
  const found = await findCore({ NOD_BIN: bin });
  assert.equal(found.bin, bin);
  assert.equal(found.version.protocol, 1);
  assert.equal(typeof found.version.nod, "string");
});

test("findCore: a core speaking another protocol fails naming both versions", async () => {
  const fake = join(dir, "fake-nod");
  writeFileSync(fake, `#!/bin/sh\necho '{"nod":"9.9.9","protocol":2}'\n`);
  chmodSync(fake, 0o755);
  await assert.rejects(
    () => findCore({ NOD_BIN: fake }),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.match(err.message, /protocol/i);
      assert.match(err.message, /\b1\b/); // the version the adapter requires
      assert.match(err.message, /\b2\b/); // the version the core reports
      return true;
    },
  );
});

test("runExec: runs a command against the real core and parses the response", async () => {
  // nod only runs commands that carry or collect a secret / sudo password.
  const resp = await runExec(bin, { version: 1, command: "echo hi", secrets: { TOKEN: "x" } });
  assert.equal(resp.version, 1);
  assert.equal(resp.ok, true);
  assert.equal(resp.exit_code, 0);
  assert.match(resp.output, /hi/);
  assert.equal(resp.truncated ?? false, false);
});

test("runExec: a non-zero exit is reported with its exit code", async () => {
  const resp = await runExec(bin, { version: 1, command: "exit 3", secrets: { TOKEN: "x" } });
  assert.equal(resp.ok, false);
  assert.equal(resp.exit_code, 3);
});

test("runExec: an invalid request comes back as an error response", async () => {
  const resp = await runExec(bin, { version: 1, command: "" });
  assert.equal(resp.ok, false);
  assert.equal(resp.exit_code, -1);
  assert.ok((resp.error ?? "").length > 0);
});

test("runExec: an aborted signal kills the child and rejects", async () => {
  const slow = join(dir, "slow-nod");
  writeFileSync(slow, "#!/bin/sh\nsleep 30\n");
  chmodSync(slow, 0o755);
  const ac = new AbortController();
  const start = Date.now();
  const t = setTimeout(() => ac.abort(), 200);
  try {
    await assert.rejects(
      () => runExec(slow, { version: 1, command: "sleep 30" }, ac.signal),
      /abort/i,
    );
  } finally {
    clearTimeout(t);
  }
  assert.ok(Date.now() - start < 10_000, "abort did not kill the child promptly");
});

test("runExec: an already-aborted signal rejects without running", async () => {
  const ac = new AbortController();
  ac.abort();
  await assert.rejects(
    () => runExec(join(dir, "missing"), { version: 1, command: "echo hi" }, ac.signal),
    /abort/i,
  );
});

test("R1-002: runExecRedacted redacts a secret printed by a non-JSON core error", async () => {
  const fake = join(dir, "leaky-nod");
  const secret = "L34KFAKESECRET"; // fake test value, not a credential
  writeFileSync(
    fake,
    `#!/bin/sh\necho "leaked ${secret} value" >&2\nprintf 'not json'\n`,
  );
  chmodSync(fake, 0o755);
  await assert.rejects(
    () => runExecRedacted(fake, { version: 1, command: "true" }, [secret]),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.ok(!err.message.includes(secret), "secret leaked into the thrown error");
      assert.ok(err.message.includes("[REDACTED]"), "redaction marker missing");
      assert.match(err.message, /nod core exec produced no response/);
      return true;
    },
  );
});

test("runExecRedacted: successful runs pass through unchanged", async () => {
  const resp = await runExecRedacted(
    bin,
    { version: 1, command: "echo hi", secrets: { TOKEN: "x" } },
    ["unused"],
  );
  assert.equal(resp.ok, true);
  assert.match(resp.output, /hi/);
});

test("runExec: a missing core fails with the exact install hint", async () => {
  await assert.rejects(
    () => runExec(join(dir, "missing"), { version: 1, command: "echo hi" }),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, NOT_FOUND);
      return true;
    },
  );
});
