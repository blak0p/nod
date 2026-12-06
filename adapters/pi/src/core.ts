// Core detection and execution for the nod core binary.
// Pure module: no imports from @earendil-works/* or typebox, so node --test
// can run it directly.

import { spawn } from "node:child_process";

/** The protocol version this adapter speaks (protocol v1). */
export const PROTOCOL_VERSION = 1;

/** The exact error required by the spec when the core is missing (S11). */
export const CORE_NOT_FOUND_MESSAGE =
  "nod core not found: install it with `cd core && go build -o ~/.local/bin/nod ./cmd/nod` or set NOD_BIN.";

export interface CoreVersion {
  nod: string;
  protocol: number;
}

export interface CoreResponse {
  version: number;
  ok: boolean;
  exit_code: number;
  output: string;
  truncated?: boolean;
  error?: string;
}

export class CoreNotFoundError extends Error {
  constructor(message: string = CORE_NOT_FOUND_MESSAGE) {
    super(message);
    this.name = "CoreNotFoundError";
  }
}

export class ProtocolMismatchError extends Error {
  constructor(coreProtocol: number) {
    super(
      `nod core protocol mismatch: this adapter requires protocol ${PROTOCOL_VERSION}, ` +
        `but the core reports protocol ${coreProtocol}. Update the core or use an adapter that speaks protocol ${coreProtocol}.`,
    );
    this.name = "ProtocolMismatchError";
  }
}

interface Capture {
  stdout: string;
  stderr: string;
  code: number | null;
}

function runCapture(
  bin: string,
  args: string[],
  stdinData?: string,
  signal?: AbortSignal,
): Promise<Capture> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new Error("nod core run aborted"));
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
      child.kill(); // stop the core (and the command it spawned) on abort
      reject(new Error("nod core run aborted"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
    child.stdout.on("data", (d: Buffer) => (stdout += d));
    child.stderr.on("data", (d: Buffer) => (stderr += d));
    child.on("error", (err: NodeJS.ErrnoException) => {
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
export async function findCore(
  env: NodeJS.ProcessEnv = process.env,
): Promise<{ bin: string; version: CoreVersion }> {
  const bin = (env.NOD_BIN ?? "").trim() || "nod";
  const { stdout, code } = await runCapture(bin, ["version"]);
  if (code !== 0) {
    throw new CoreNotFoundError();
  }
  let info: unknown;
  try {
    info = JSON.parse(stdout);
  } catch {
    throw new CoreNotFoundError();
  }
  const version = info as Partial<CoreVersion> | null;
  if (!version || typeof version.protocol !== "number") {
    throw new CoreNotFoundError();
  }
  if (version.protocol !== PROTOCOL_VERSION) {
    throw new ProtocolMismatchError(version.protocol);
  }
  return { bin, version: version as CoreVersion };
}

/**
 * Spawn `nod exec`, write the request JSON to stdin, parse the response.
 * When `signal` aborts, the child is killed and the promise rejects.
 */
export async function runExec(
  bin: string,
  request: unknown,
  signal?: AbortSignal,
): Promise<CoreResponse> {
  const { stdout, stderr, code } = await runCapture(
    bin,
    ["exec"],
    `${JSON.stringify(request)}\n`,
    signal,
  );
  let resp: CoreResponse;
  try {
    resp = JSON.parse(stdout) as CoreResponse;
  } catch {
    const detail = stderr.trim().slice(0, 200);
    throw new Error(
      `nod core exec produced no response${detail ? `: ${detail}` : ""}${
        code !== null ? ` (exit ${code})` : ""
      }`,
    );
  }
  return resp;
}
