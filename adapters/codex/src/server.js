#!/usr/bin/env node
// Dependency-free MCP stdio server exposing the `sudo` and `secrets` tools.
// JSON-RPC 2.0, newline-delimited. No harness-side prompt: every call opens
// nod's own native window (Run/Deny), the only approval. Secret
// and sudo values never pass through here: the request carries names only and
// the core collects the values itself. Nothing is
// written to stderr or logs.

import { createInterface } from "node:readline";
import { findCore, runExec } from "./core.js";
import { buildRequest, formatResult, reasonError, responseProblem, DEFAULT_ADAPTER_NAME } from "./request.js";

// The adapter name sent to the core: `--adapter <name>` lets another agent
// (Antigravity) reuse this server and still show its own name in the window.
const argIdx = process.argv.indexOf("--adapter");
if (argIdx >= 0 && (!process.argv[argIdx + 1] || process.argv[argIdx + 1].startsWith("-"))) {
  process.stderr.write("nod: --adapter needs a value, e.g. `--adapter antigravity`\n");
  process.exit(1);
}
const ADAPTER_NAME = (argIdx >= 0 && process.argv[argIdx + 1]) || DEFAULT_ADAPTER_NAME;

const SUPPORTED_VERSIONS = ["2025-06-18", "2025-03-26", "2024-11-05"];

// Never readOnlyHint: true — that would make Codex skip approval entirely.
const ANNOTATIONS = { readOnlyHint: false, destructiveHint: true, idempotentHint: false, openWorldHint: true };
const REASON = {
  type: "string",
  maxLength: 200,
  description:
    "Required. One line, at most 200 characters: why you run this command. The user reads it above the command in nod's window.",
};
const TIMEOUT = { type: "number", description: "Run timeout in seconds (core default: 600)." };

export const SUDO_TOOL = {
  name: "sudo",
  title: "sudo",
  description:
    "Run a shell command as root. The user approves it (and types the sudo password) in nod's native window; " +
    "the password never reaches you. You only see the output, with every secret value redacted. " +
    "You must give a `reason`: one line, at most 200 characters, saying why you run this command. Commands run in sh on Linux/macOS and in PowerShell on Windows.",
  inputSchema: {
    type: "object",
    properties: {
      command: { type: "string", description: "The shell command to run as root (sh on Linux/macOS, PowerShell on Windows)." },
      reason: REASON,
      timeout_seconds: TIMEOUT,
    },
    required: ["command", "reason"],
  },
  annotations: ANNOTATIONS,
};

export const SECRETS_TOOL = {
  name: "secrets",
  title: "secrets",
  description:
    "Run a shell command with the named secrets injected. The user types the values " +
    "in nod's native window; the values are never shown to you. You only see the output, with every secret value redacted. " +
    "You must give a `reason`: one line, at most 200 characters, saying why you run this command. " +
    "Secrets reach the command as environment variables named exactly as requested: reference them as `$NAME` (sh, Linux/macOS) or `$env:NAME` (PowerShell, Windows). Commands run in sh on Linux/macOS and in PowerShell on Windows.",
  inputSchema: {
    type: "object",
    properties: {
      command: { type: "string", description: "The shell command to run, in sh on Linux/macOS or PowerShell on Windows; reference secrets as $NAME (sh) or $env:NAME (PowerShell)." },
      secrets: {
        type: "array",
        items: { type: "string" },
        minItems: 1,
        description: "Names of the environment variables to provide, exactly as the command references them (NAMES only, never values).",
      },
      reason: REASON,
      timeout_seconds: TIMEOUT,
    },
    required: ["command", "reason", "secrets"],
  },
  annotations: ANNOTATIONS,
};

export const TOOLS = [SUDO_TOOL, SECRETS_TOOL];

/**
 * T8: reject every argument key the tool's own inputSchema does not declare.
 * A parser that ignores undeclared keys would silently drop them — a stray
 * `secrets` on the sudo tool would run the command as root without the named
 * secret, a stray `sudo` on the secrets tool would run it unelevated. The
 * keys are named, sorted; nothing runs for an unexpected argument (the caller
 * gets the error before any core probe or spawn).
 */
function unexpectedArgumentError(name, e) {
  const tool = TOOLS.find((x) => x.name === name);
  const declared = Object.keys(tool.inputSchema.properties);
  const unexpected = Object.keys(e).filter((k) => !declared.includes(k)).sort();
  if (unexpected.length === 0) return null;
  const word = unexpected.length === 1 ? "argument" : "arguments";
  return `invalid input: unexpected ${word}: ${unexpected.join(", ")}`;
}

function parseArgs(name, a) {
  const e = a && typeof a === "object" && !Array.isArray(a) ? a : {};
  const unexpected = unexpectedArgumentError(name, e);
  if (unexpected) return { error: unexpected };
  if (typeof e.command !== "string" || e.command.trim() === "") {
    return { error: "invalid input: command must be a non-empty string" };
  }
  const badReason = reasonError(e.reason);
  if (badReason) return { error: badReason };
  let secretNames = [];
  if (name === "secrets") {
    if (!Array.isArray(e.secrets) || e.secrets.length === 0 || e.secrets.some((s) => typeof s !== "string" || s === "")) {
      return { error: "invalid input: secrets must be a non-empty array of names (strings)" };
    }
    secretNames = e.secrets;
  }
  let timeoutSeconds;
  if (e.timeout_seconds !== undefined) {
    if (typeof e.timeout_seconds !== "number" || !Number.isFinite(e.timeout_seconds) || e.timeout_seconds < 1) {
      return { error: "invalid input: timeout_seconds must be at least 1 second" };
    }
    timeoutSeconds = Math.floor(e.timeout_seconds);
  }
  return { command: e.command, reason: e.reason, secretNames, sudo: name === "sudo", timeoutSeconds };
}

const textResult = (text, isError) => ({ content: [{ type: "text", text }], isError });

async function runTool(name, args, signal) {
  const p = parseArgs(name, args);
  if (p.error) return textResult(p.error, true);
  try {
    const { bin } = await findCore(process.env, { signal }, ADAPTER_NAME);
    const resp = await runExec(bin, buildRequest({ ...p, cwd: process.cwd(), adapterName: ADAPTER_NAME }), signal);
    const problem = responseProblem(resp, ADAPTER_NAME);
    if (problem) return textResult(problem, true);
    return textResult(formatResult(resp), resp.ok !== true);
  } catch (err) {
    return textResult(String(err?.message ?? err), true);
  }
}

export function main(input = process.stdin, output = process.stdout) {
  const inflight = new Map(); // request id -> AbortController
  const send = (msg) => output.write(`${JSON.stringify({ jsonrpc: "2.0", ...msg })}\n`);
  const reply = (id, result) => send({ id, result });
  const fail = (id, code, message) => send({ id, error: { code, message } });

  const handle = async (msg) => {
    const { id, method, params } = msg;
    const isRequest = id !== undefined && id !== null && typeof method === "string";
    if (!isRequest) {
      if (method === "notifications/cancelled") inflight.get(params?.requestId)?.abort();
      return; // other notifications and stray responses are ignored
    }
    switch (method) {
      case "initialize": {
        const asked = params?.protocolVersion;
        reply(id, {
          protocolVersion: SUPPORTED_VERSIONS.includes(asked) ? asked : SUPPORTED_VERSIONS[0],
          capabilities: { tools: { listChanged: false } },
          serverInfo: { name: "nod", version: "0.1.0" },
        });
        return;
      }
      case "ping":
        reply(id, {});
        return;
      case "tools/list":
        reply(id, { tools: TOOLS });
        return;
      case "tools/call": {
        if (!TOOLS.some((x) => x.name === params?.name)) {
          fail(id, -32602, `Unknown tool: ${String(params?.name)}`);
          return;
        }
        const controller = new AbortController();
        inflight.set(id, controller);
        const result = await runTool(params.name, params.arguments, controller.signal);
        inflight.delete(id);
        // A cancelled request gets no response (MCP cancellation).
        if (!controller.signal.aborted) reply(id, result);
        return;
      }
      default:
        fail(id, -32601, `Method not found: ${method}`);
    }
  };

  const rl = createInterface({ input, crlfDelay: Infinity });
  const pending = new Set();
  rl.on("line", (line) => {
    if (line.trim() === "") return;
    let msg;
    try {
      msg = JSON.parse(line);
    } catch {
      fail(null, -32700, "Parse error");
      return;
    }
    if (!msg || typeof msg !== "object") return;
    const p = handle(msg).catch(() => {
      if (msg.id !== undefined && msg.id !== null) fail(msg.id, -32603, "Internal error");
    });
    pending.add(p);
    p.finally(() => pending.delete(p));
  });
  const shutdown = () => {
    for (const c of inflight.values()) c.abort(); // kills the nod exec children
    Promise.allSettled([...pending]).then(() => process.exit(0));
  };
  rl.on("close", shutdown);
  process.on("SIGTERM", shutdown);
  process.on("SIGINT", shutdown);
}

import { fileURLToPath } from "node:url";
import { realpathSync } from "node:fs";
if (process.argv[1] && realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) main();
