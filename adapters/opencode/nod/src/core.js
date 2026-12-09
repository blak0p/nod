// Core detection and execution for the nod core binary. Ported from
// adapters/pi/src/core.ts (same protocol v1 contract). Pure module: no
// @opencode/plugin import, node --test safe.

import { spawn } from "node:child_process";

/** The protocol version this adapter speaks (protocol v1). */
export const PROTOCOL_VERSION = 1;

/** The exact error required when the core is missing. */
export const CORE_NOT_FOUND_MESSAGE =
  "nod core not found: install it with `cd core && go build -o ~/.local/bin/nod ./cmd/nod` or set NOD_BIN.";

export class CoreNotFoundError extends Error {
  constructor(message = CORE_NOT_FOUND_MESSAGE) {
    super(message);
    this.name = "CoreNotFoundError";
  }
}

export class ProtocolMismatchError extends Error {
  constructor(coreProtocol) {
    super(
      `nod core protocol mismatch: this adapter requires protocol ${PROTOCOL_VERSION}, ` +
        `but the core reports protocol ${coreProtocol}. Update the core or use an adapter that speaks protocol ${coreProtocol}.`,
    );
    this.name = "ProtocolMismatchError";
  }
}

/**
 * The signal aborted BEFORE the child was spawned: nothing ran (S4). The
 * plugin reports this as "nothing was run", distinct from an abort while the
 * command runs (which may have partially run).
 */
export class SpawnAbortedError extends Error {
  constructor() {
    super("nod core run aborted before spawn");
    this.name = "SpawnAbortedError";
  }
}

function runCapture(bin, args, stdinData, signal) {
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
    let stderr = "";
    let settled = false;
    const onAbort = () => {
      if (settled) return;
      settled = true;
      signal?.removeEventListener("abort", onAbort);
      // S4: stop the core child on abort; the core kills the whole process
      // tree it started when it goes down.
      child.kill();
      reject(new Error("nod core run aborted"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
    child.stdout.on("data", (d) => (stdout += d));
    child.stderr.on("data", (d) => (stderr += d));
    child.on("error", (err) => {
      if (settled) return;
      settled = true;
      signal?.removeEventListener("abort", onAbort);
      if (err.code === "ENOENT" || err.code === "EACCES") {
        reject(new CoreNotFoundError());
      } else {
        reject(new Error(`nod core could not run: ${err.message}`));
      }
    });
    child.on("close", (code) => {
      if (settled) return;
      settled = true;
      signal?.removeEventListener("abort", onAbort);
      resolve({ stdout, stderr, code });
    });
    child.stdin.end(stdinData);
  });
}

/**
 * Find the core: `$NOD_BIN` when set, else `nod` on PATH. Runs `nod version`
 * and checks the protocol. Throws CoreNotFoundError or ProtocolMismatchError.
 */
export async function findCore(env = process.env) {
  const bin = (env.NOD_BIN ?? "").trim() || "nod";
  const { stdout, code } = await runCapture(bin, ["version"]);
  if (code !== 0) {
    throw new CoreNotFoundError();
  }
  let info;
  try {
    info = JSON.parse(stdout);
  } catch {
    throw new CoreNotFoundError();
  }
  if (!info || typeof info !== "object" || typeof info.protocol !== "number") {
    throw new CoreNotFoundError();
  }
  if (info.protocol !== PROTOCOL_VERSION) {
    throw new ProtocolMismatchError(info.protocol);
  }
  return { bin, version: info };
}

/**
 * Spawn `nod exec`, write the request JSON to stdin, parse the response.
 * When `signal` aborts, the child is killed and the promise rejects (S4).
 */
export async function runExec(bin, request, signal) {
  const { stdout, stderr, code } = await runCapture(
    bin,
    ["exec"],
    `${JSON.stringify(request)}\n`,
    signal,
  );
  let resp;
  try {
    resp = JSON.parse(stdout);
  } catch {
    const detail = stderr.trim().slice(0, 200);
    throw new Error(
      `nod core exec produced no response${detail ? `: ${detail}` : ""}${
        code !== null ? ` (exit ${code})` : ""
      }`,
    );
  }
  if (!resp || typeof resp !== "object" || typeof resp.ok !== "boolean") {
    throw new Error("nod core exec produced no valid response");
  }
  return resp;
}