// S6: the real core execution against a throwaway shell script. The script
// replaces itself with `sleep 30` (exec), so its pid IS the sleep process:
// aborting the signal must kill it (the adapter's contract: the signal kills
// the core child; the real core kills the whole process tree when it goes
// down). No nod binary needed.

import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync, chmodSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  runExec,
  findCore,
  SpawnAbortedError,
  CoreNotFoundError,
  ProtocolMismatchError,
  CORE_NOT_FOUND_MESSAGE,
  PROTOCOL_VERSION,
} from "../nod/src/core.js";

const isPosix = process.platform !== "win32";

function pidAlive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

// The real check uses a wrapper script that runExec spawns as `wrapper exec`:
// the wrapper runs a child script that `exec sleep 30`s (recording its pid),
// so killing the child tree on abort is observed via the pid.
test("runExec: aborting the signal terminates the child process tree (pid dead)", async (t) => {
  if (!isPosix) {
    // R3-posix-only-test: POSIX signals and process-group kill do not exist
    // on win32 the same way; the guard states the reason and the suite stays green.
    t.skip("POSIX-only: the abort test relies on POSIX signals and process-group kill");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-core-tree-"));
  // Teardown: the test removes the scratch dir it created itself.
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const pidFile = join(dir, "pid");
  const wrapper = join(dir, "nod-wrapper");
  const childScript = join(dir, "child.sh");
  writeFileSync(childScript, `#!/bin/sh\necho $$ > "${pidFile}"\nexec sleep 30\n`);
  chmodSync(childScript, 0o755);
  // runExec spawns `<bin> exec`; the wrapper ignores its args, starts the
  // child script in its own process group (like nod does) and waits.
  writeFileSync(
    wrapper,
    `#!/bin/sh\n/bin/sh "${childScript}" &\nchild=$!\ntrap 'kill -- -"$child" 2>/dev/null; kill "$child" 2>/dev/null; exit 143' TERM INT\nwait "$child"\n`,
  );
  chmodSync(wrapper, 0o755);

  const controller = new AbortController();
  const runPromise = runExec(wrapper, { version: 2, command: "true" }, controller.signal);
  const rejection = assert.rejects(() => runPromise, /nod core run aborted/);

  // Wait for the child script to write its pid.
  let pid = -1;
  for (let i = 0; i < 300; i++) {
    try {
      const content = readFileSync(pidFile, "utf8").trim();
      if (content !== "") {
        pid = Number(content);
        break;
      }
    } catch {
      // not written yet
    }
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  assert.ok(pid > 0, "child script never wrote its pid file");
  assert.ok(pidAlive(pid), "child should be alive before the abort");

  controller.abort();
  await rejection;

  // Give the kill a moment to land, then assert the child pid is dead.
  for (let i = 0; i < 100 && pidAlive(pid); i++) {
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  assert.ok(!pidAlive(pid), `pid ${pid} should be dead after the abort`);
});

test("runExec: an already-aborted signal rejects with SpawnAbortedError and spawns nothing", async () => {
  const controller = new AbortController();
  controller.abort();
  await assert.rejects(
    () => runExec("/bin/does-not-exist-nod", { version: 2, command: "true" }, controller.signal),
    (err: unknown) => {
      assert.ok(err instanceof SpawnAbortedError);
      return true;
    },
  );
});

test("runExec: a stdin write error (EPIPE) rejects cleanly and the process stays up", async (t) => {
  if (!isPosix) {
    t.skip("POSIX-only: relies on pipe EPIPE semantics when the reader exits");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-core-epipe-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  // A core stand-in that exits immediately WITHOUT reading stdin.
  const wrapper = join(dir, "nod-early-exit");
  writeFileSync(wrapper, `#!/bin/sh\nexit 0\n`);
  chmodSync(wrapper, 0o755);
  // A request large enough that the stdin write spans multiple pipe chunks:
  // the child exits mid-write, so the write must surface EPIPE as an error
  // event — handled, not an uncaught exception (R3-stdin-epipe).
  const bigRequest = { version: 2, command: "x".repeat(4 * 1024 * 1024) };
  await assert.rejects(
    () => runExec(wrapper, bigRequest),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      // A normal tool error either way: the write failed, or the child
      // produced no response. What must NOT happen is an uncaught exception.
      assert.ok(/no response|could not write/i.test(err.message), `unexpected message: ${err.message}`);
      return true;
    },
  );
  // If the stdin error were unhandled, the process would already be dead.
  assert.ok(true);
});

test("findCore: NOD_BIN selects the binary; PATH fallback when unset", async (t) => {
  if (!isPosix) {
    t.skip("POSIX-only: shell scripts as fake core binaries");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-core-find-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const fakeNod = join(dir, "nod");
  writeFileSync(
    fakeNod,
    `#!/bin/sh\nif [ "$1" = "version" ]; then printf '%s\\n' '{"nod":"2.5.0","protocol":${PROTOCOL_VERSION}}'; exit 0; fi\nexit 1\n`,
  );
  chmodSync(fakeNod, 0o755);
  // NOD_BIN wins.
  const viaEnv = await findCore({ NOD_BIN: fakeNod });
  assert.equal(viaEnv.bin, fakeNod);
  assert.equal(viaEnv.version.protocol, PROTOCOL_VERSION);
  // Unset NOD_BIN with the dir on PATH finds the same binary by name.
  const viaPath = await findCore({ NOD_BIN: "", PATH: `${dir}:${process.env.PATH ?? ""}` });
  assert.equal(viaPath.bin, "nod");
});

test("findCore: not found, non-zero exit, invalid JSON, missing protocol, protocol mismatch", async (t) => {
  if (!isPosix) {
    t.skip("POSIX-only: shell scripts as fake core binaries");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-core-find-bad-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const write = (name: string, body: string) => {
    const p = join(dir, name);
    writeFileSync(p, `#!/bin/sh\n${body}\n`);
    chmodSync(p, 0o755);
    return p;
  };
  // Missing binary.
  await assert.rejects(
    () => findCore({ NOD_BIN: join(dir, "no-such-nod") }),
    (err: unknown) => err instanceof CoreNotFoundError && err.message === CORE_NOT_FOUND_MESSAGE,
  );
  // Non-zero exit.
  await assert.rejects(
    () => findCore({ NOD_BIN: write("nod-fail", "exit 3") }),
    CoreNotFoundError,
  );
  // Invalid JSON.
  await assert.rejects(
    () => findCore({ NOD_BIN: write("nod-badjson", "printf '%s\\n' 'not json'") }),
    CoreNotFoundError,
  );
  // JSON without a numeric protocol.
  await assert.rejects(
    () => findCore({ NOD_BIN: write("nod-noproto", "printf '%s\\n' '{\"nod\":\"1\"}'") }),
    CoreNotFoundError,
  );
  // Protocol mismatch: refuses with the exact message.
  await assert.rejects(
    () => findCore({ NOD_BIN: write("nod-oldproto", "printf '%s\\n' '{\"protocol\":1}'") }),
    (err: unknown) => {
      assert.ok(err instanceof ProtocolMismatchError);
      assert.ok(err.message.includes("requires protocol 2"));
      assert.ok(err.message.includes("reports protocol 1"));
      assert.ok(err.message.includes("`nod update`"), "an older core is updated with nod update");
      return true;
    },
  );
});

test("findCore: a hanging `nod version` times out", async (t) => {
  if (!isPosix) {
    t.skip("POSIX-only: shell scripts as fake core binaries");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-core-find-timeout-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const hang = join(dir, "nod-hang");
  writeFileSync(hang, `#!/bin/sh\nexec sleep 30\n`);
  chmodSync(hang, 0o755);
  await assert.rejects(
    () => findCore({ NOD_BIN: hang }, { timeoutMs: 150 }),
    /timed out/,
  );
});

test("findCore: an aborted signal stops the version probe (SpawnAbortedError)", async (t) => {
  if (!isPosix) {
    t.skip("POSIX-only: shell scripts as fake core binaries");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-core-find-abort-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const hang = join(dir, "nod-hang");
  writeFileSync(hang, `#!/bin/sh\nexec sleep 30\n`);
  chmodSync(hang, 0o755);
  // Pre-aborted: nothing is spawned at all.
  const pre = new AbortController();
  pre.abort();
  await assert.rejects(
    () => findCore({ NOD_BIN: hang }, { signal: pre.signal }),
    SpawnAbortedError,
  );
  // Mid-probe abort: the probe child is killed and the call rejects.
  const mid = new AbortController();
  const probe = findCore({ NOD_BIN: hang }, { signal: mid.signal });
  setTimeout(() => mid.abort(), 30);
  await assert.rejects(() => probe);
});

test("runExec: a valid JSON response is returned as-is", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "nod-core-ok-"));
  // Teardown: the test removes the scratch dir it created itself.
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const wrapper = join(dir, "nod-wrapper");
  writeFileSync(
    wrapper,
    `#!/bin/sh\nprintf '%s\\n' '{"version":2,"ok":true,"exit_code":0,"output":"hi\\n"}'\n`,
  );
  chmodSync(wrapper, 0o755);
  const resp = await runExec(wrapper, { version: 2, command: "true" });
  assert.equal(resp.ok, true);
  assert.equal(resp.exit_code, 0);
  assert.equal(resp.output, "hi\n");
});