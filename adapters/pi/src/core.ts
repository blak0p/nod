// Core detection and execution for the nod core binary.
// Pure module: no imports from @earendil-works/* or typebox, so node --test
// can run it directly.

import { spawn } from "node:child_process";

/** The protocol version this adapter speaks (protocol v2). */
export const PROTOCOL_VERSION = 2;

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
  error_code?: string;
}

export class CoreNotFoundError extends Error {
  constructor(message: string = CORE_NOT_FOUND_MESSAGE) {
    super(message);
    this.name = "CoreNotFoundError";
  }
}

export class ProtocolMismatchError extends Error {
  constructor(coreProtocol: number, adapterName: string = "pi") {
    super(
      `nod core protocol mismatch: this adapter requires protocol ${PROTOCOL_VERSION}, ` +
        `but the core reports protocol ${coreProtocol}. ` +
        (coreProtocol < PROTOCOL_VERSION
          ? "Update the core with `nod update`."
          : `Update this adapter: re-run \`nod setup --agents ${adapterName}\` (it pins the latest @blak0p/nod-pi package).`),
    );
    this.name = "ProtocolMismatchError";
  }
}

interface Capture {
  stdout: string;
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
    let settled = false;
    let closeCode: number | null = null;
    let closeSeen = false;
    let stdoutEnded = false;
    const tryResolve = () => {
      // Resolve only once the process has closed AND stdout has ended:
      // resolving on 'close' alone can race a final 'data' chunk, and
      // resolving on 'exit' would drop output still in the pipe.
      if (settled || !closeSeen || !stdoutEnded) return;
      settled = true;
      signal?.removeEventListener("abort", onAbort);
      resolve({ stdout, code: closeCode });
    };
    const onAbort = () => {
      if (settled) return;
      settled = true;
      signal?.removeEventListener("abort", onAbort);
      child.kill(); // stop the core (and the command it spawned) on abort
      reject(new Error("nod core run aborted"));
    };
    signal?.addEventListener("abort", onAbort, { once: true });
    child.stdout.on("data", (d: Buffer) => (stdout += d));
    child.stdout.on("end", () => {
      stdoutEnded = true;
      tryResolve();
    });
    child.stderr.on("data", () => {}); // drained, never surfaced
    // A child that exits before stdin is written (e.g. a missing or
    // immediately-failing core) raises EPIPE on the stdin stream: swallow it
    // instead of crashing with an unhandled 'error' event; the 'close'
    // handler still reports the real outcome.
    child.stdin.on("error", () => {});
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
      closeCode = code;
      closeSeen = true;
      tryResolve();
    });
    try {
      child.stdin.end(stdinData);
    } catch {
      // Stdin already closed (child exited first); 'close' decides.
    }
  });
}

/**
 * Find the core: `$NOD_BIN` when set, else `nod` on PATH. Runs `nod version`
 * and checks the protocol. Throws CoreNotFoundError or ProtocolMismatchError.
 */
export async function findCore(
  env: NodeJS.ProcessEnv = process.env,
  adapterName: string = "pi",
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
    throw new ProtocolMismatchError(version.protocol, adapterName);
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
  const { stdout, code } = await runCapture(
    bin,
    ["exec"],
    `${JSON.stringify(request)}\n`,
    signal,
  );
  let resp: CoreResponse;
  try {
    resp = JSON.parse(stdout) as CoreResponse;
  } catch {
    // The core's stderr is deliberately not echoed.
    throw new Error(`nod core exec produced no response${code !== null ? ` (exit ${code})` : ""}`);
  }
  if (!resp || typeof resp !== "object" || typeof resp.ok !== "boolean") {
    throw new Error("nod core exec produced no valid response");
  }
  return resp;
}
