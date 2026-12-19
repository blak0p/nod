// Core detection and execution for the nod core binary (protocol v2), ported
// from adapters/opencode/nod/src/core.js. Pure module, no dependencies.
// The core is `$NOD_BIN` when set, else `nod` on the PATH of the Codex process.

import { spawn } from "node:child_process";

export const PROTOCOL_VERSION = 2;

export const CORE_NOT_FOUND_MESSAGE =
  "nod core not found: install it with `cd core && go build -o ~/.local/bin/nod ./cmd/nod` (it must be on the PATH of the Codex process) or set NOD_BIN.";

export class CoreNotFoundError extends Error {
  constructor(message = CORE_NOT_FOUND_MESSAGE) {
    super(message);
    this.name = "CoreNotFoundError";
  }
}

export class ProtocolMismatchError extends Error {
  constructor(coreProtocol, adapterName = "codex") {
    super(
      `nod core protocol mismatch: this adapter requires protocol ${PROTOCOL_VERSION}, ` +
        `but the core reports protocol ${coreProtocol}. ` +
        (coreProtocol < PROTOCOL_VERSION
          ? "Update the core with `nod update`."
          : `Update this adapter: re-run \`nod setup --agents ${adapterName}\` (it pins the latest nod-codex package).`),
    );
    this.name = "ProtocolMismatchError";
  }
}

/** The signal aborted before the child was spawned: nothing ran. */
export class SpawnAbortedError extends Error {
  constructor() {
    super("nod core run aborted before spawn");
    this.name = "SpawnAbortedError";
  }
}

export const VERSION_TIMEOUT_MS = 5000;

/**
 * Windows tree-kill arguments for a child pid, or null when the platform
 * does not need them. Node's child.kill() on Windows is TerminateProcess: it
 * kills the core immediately, before the core can run its own taskkill /T /F
 * tree kill, so the command's process tree is orphaned (R3-001 /
 * R4-win-cancel-orphans). taskkill /T /F /PID takes the core and its whole
 * tree down in one step — the same tool the core's own Windows adapter uses
 * for its cancel path. Everywhere else the answer is null: child.kill()
 * sends SIGTERM and the core cancels and kills the command's tree itself
 * (T5), a path that stays unchanged.
 */
export function treeKillArgs(platform, pid) {
  if (platform === "win32" && pid) {
    return { program: "taskkill", args: ["/T", "/F", "/PID", String(pid)] };
  }
  return null;
}

/**
 * Kill a spawned core child on cancel. win32 kills the whole process tree
 * with taskkill (see treeKillArgs); every other platform keeps child.kill()
 * (SIGTERM). spawnFn is injectable for tests; production passes spawn.
 * When the tree kill cannot be spawned (no pid, spawn error), child.kill()
 * still takes the core down — better than leaving it running.
 */
export function killCoreChild(child, platform = process.platform, spawnFn = spawn) {
  const kill = treeKillArgs(platform, child.pid);
  if (!kill) {
    child.kill();
    return;
  }
  const proc = spawnFn(kill.program, kill.args, { stdio: "ignore" });
  proc.on("error", () => child.kill());
}

function runCapture(bin, args, stdinData, signal, opts = {}) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new SpawnAbortedError());
      return;
    }
    let child;
    try {
      child = spawn(bin, args, { stdio: ["pipe", "pipe", "pipe"] });
    } catch {
      reject(new CoreNotFoundError());
      return;
    }
    let stdout = "";
    let settled = false;
    let timer;
    const cleanup = () => {
      signal?.removeEventListener("abort", onAbort);
      if (timer) clearTimeout(timer);
    };
    const onAbort = () => {
      if (settled) return;
      settled = true;
      cleanup();
      // Unix: SIGTERM (child.kill()'s default) — the core cancels and kills
      // the command's process tree on SIGTERM (core fix, T5). Windows:
      // child.kill() would be a TerminateProcess that orphans the tree
      // before the core's own tree kill runs, so killCoreChild takes the
      // whole tree down with taskkill /T /F instead (R3-001).
      killCoreChild(child);
      reject(new Error("nod core run aborted"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
    if (opts.timeoutMs > 0) {
      timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        cleanup();
        child.kill();
        reject(new Error("nod core version probe timed out"));
      }, opts.timeoutMs);
    }
    child.stdout.on("data", (d) => (stdout += d));
    child.stderr.on("data", () => {}); // drained, never surfaced
    child.on("error", (err) => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(
        err.code === "ENOENT" || err.code === "EACCES"
          ? new CoreNotFoundError()
          : new Error(`nod core could not run: ${err.message}`),
      );
    });
    // EPIPE when the child exits without reading: a normal tool error, not a crash.
    child.stdin.on("error", (err) => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(new Error(`nod core exec could not write the request: ${err.message}`));
    });
    child.on("close", (code) => {
      if (settled) return;
      settled = true;
      cleanup();
      resolve({ stdout, code });
    });
    child.stdin.end(stdinData);
  });
}

/** Find the core and check protocol v2. */
export async function findCore(env = process.env, opts = {}, adapterName = "codex") {
  const bin = (env.NOD_BIN ?? "").trim() || "nod";
  const { stdout, code } = await runCapture(bin, ["version"], undefined, opts.signal, {
    timeoutMs: opts.timeoutMs ?? VERSION_TIMEOUT_MS,
  });
  if (code !== 0) throw new CoreNotFoundError();
  let info;
  try {
    info = JSON.parse(stdout);
  } catch {
    throw new CoreNotFoundError();
  }
  if (!info || typeof info !== "object" || typeof info.protocol !== "number") {
    throw new CoreNotFoundError();
  }
  if (info.protocol !== PROTOCOL_VERSION) throw new ProtocolMismatchError(info.protocol, adapterName);
  return { bin, version: info };
}

/** Spawn `nod exec`, write the request JSON, parse the response. Abort kills the child. */
export async function runExec(bin, request, signal) {
  const { stdout, code } = await runCapture(bin, ["exec"], `${JSON.stringify(request)}\n`, signal);
  let resp;
  try {
    resp = JSON.parse(stdout);
  } catch {
    // The core's stderr is deliberately not echoed: nothing unredacted leaves the adapter.
    throw new Error(`nod core exec produced no response${code !== null ? ` (exit ${code})` : ""}`);
  }
  if (!resp || typeof resp !== "object" || typeof resp.ok !== "boolean") {
    throw new Error("nod core exec produced no valid response");
  }
  return resp;
}
