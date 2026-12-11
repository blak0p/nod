// R3-001 / R4-win-cancel-orphans: the win32 cancel path. Node's child.kill()
// on Windows is TerminateProcess: it kills the core before the core can run
// its own taskkill /T /F tree kill, orphaning the command's process tree.
// The adapter must kill the whole tree on win32 and keep the Unix SIGTERM
// path (child.kill()) everywhere else. These tests pin both decisions and
// the wiring with fakes; the real Windows CI job (core (windows)) runs the
// Go tests, and this file runs on any host.

import { test } from "node:test";
import assert from "node:assert/strict";
import { treeKillArgs, killCoreChild } from "../src/core.js";

test("treeKillArgs: win32 kills the core's whole tree with taskkill /T /F /PID", () => {
  assert.deepEqual(treeKillArgs("win32", 4242), {
    program: "taskkill",
    args: ["/T", "/F", "/PID", "4242"],
  });
});

test("treeKillArgs: unix and pid-less children get no tree kill (SIGTERM path unchanged)", () => {
  assert.equal(treeKillArgs("linux", 4242), null);
  assert.equal(treeKillArgs("darwin", 4242), null);
  assert.equal(treeKillArgs("win32", undefined), null);
  assert.equal(treeKillArgs("win32", 0), null);
});

test("killCoreChild on win32 spawns taskkill for the child's tree and never TerminateProcesses the core", () => {
  const calls = [];
  const child = { pid: 4242, kill: () => calls.push("kill") };
  const fakeSpawn = (program, args, opts) => {
    calls.push({ program, args, opts });
    return { on() {} };
  };
  killCoreChild(child, "win32", fakeSpawn);
  assert.deepEqual(calls, [{ program: "taskkill", args: ["/T", "/F", "/PID", "4242"], opts: { stdio: "ignore" } }]);
});

test("killCoreChild falls back to child.kill() when the tree kill cannot be spawned", async () => {
  const calls = [];
  const child = { pid: 4242, kill: () => calls.push("kill") };
  const fakeSpawn = () => {
    const proc = { on(event, cb) { if (event === "error") queueMicrotask(() => cb(new Error("spawn failed"))); } };
    return proc;
  };
  killCoreChild(child, "win32", fakeSpawn);
  await new Promise((r) => setImmediate(r)); // let the error callback fire
  assert.deepEqual(calls, ["kill"], "a failed taskkill spawn must fall back to child.kill()");
});

test("killCoreChild on unix keeps child.kill() (SIGTERM) and never spawns taskkill", () => {
  for (const platform of ["linux", "darwin"]) {
    const calls = [];
    const child = { pid: 4242, kill: () => calls.push("kill") };
    const fakeSpawn = () => {
      calls.push("spawn");
      return { on() {} };
    };
    killCoreChild(child, platform, fakeSpawn);
    assert.deepEqual(calls, ["kill"], `${platform} must keep the SIGTERM path`);
  }
});

test("killCoreChild on win32 without a pid (spawn failed) falls back to child.kill()", () => {
  const calls = [];
  const child = { pid: undefined, kill: () => calls.push("kill") };
  killCoreChild(child, "win32", () => {
    calls.push("spawn");
    return { on() {} };
  });
  assert.deepEqual(calls, ["kill"]);
});

// The real taskkill does not exist on this host, but the fallback must keep
// the core dead: a win32-shaped child whose tree kill cannot run still gets
// child.kill(). (On real Windows taskkill exists and takes the tree down.)
test("killCoreChild defaults to process.platform and the real spawn", () => {
  const child = { pid: undefined, kill: () => {} };
  assert.doesNotThrow(() => killCoreChild(child));
});