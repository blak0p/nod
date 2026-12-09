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
import { runExec, SpawnAbortedError } from "../nod/src/core.js";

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
  const runPromise = runExec(wrapper, { version: 1, command: "true" }, controller.signal);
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
    () => runExec("/bin/does-not-exist-nod", { version: 1, command: "true" }, controller.signal),
    (err: unknown) => {
      assert.ok(err instanceof SpawnAbortedError);
      return true;
    },
  );
});

test("runExec: a valid JSON response is returned as-is", async (t) => {
  const dir = mkdtempSync(join(tmpdir(), "nod-core-ok-"));
  // Teardown: the test removes the scratch dir it created itself.
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const wrapper = join(dir, "nod-wrapper");
  writeFileSync(
    wrapper,
    `#!/bin/sh\necho '{"version":1,"ok":true,"exit_code":0,"output":"hi\\n"}'\n`,
  );
  chmodSync(wrapper, 0o755);
  const resp = await runExec(wrapper, { version: 1, command: "true" });
  assert.equal(resp.ok, true);
  assert.equal(resp.exit_code, 0);
  assert.equal(resp.output, "hi\n");
});