#!/usr/bin/env node
// Dependency-free MCP stdio server exposing the `nod_run` tool to Codex.
// JSON-RPC 2.0, newline-delimited. Approval is Codex's own (the config pins
// default_tools_approval_mode = "prompt"): this server only ever sees
// `tools/call` after an explicit Allow and adds no bypass of its own. Secret
// and sudo values never pass through here: the request carries names only and
// the core collects the values in its native masked dialog. Nothing is
// written to stderr or logs.

import { createInterface } from "node:readline";
import { findCore, runExec } from "./core.js";
import { buildRequest, formatResult } from "./request.js";

const SUPPORTED_VERSIONS = ["2025-06-18", "2025-03-26", "2024-11-05"];

export const TOOL = {
  name: "nod_run",
  title: "nod_run",
  description:
    "Run a shell command with secret environment variables injected or via sudo, after the user approves it. " +
    "The values are collected by the user in a native masked dialog and never reach you: you only see the output with every secret value redacted.",
  inputSchema: {
    type: "object",
    properties: {
      command: { type: "string", description: "The shell command to run; refer to secrets as $NAME." },
      secrets: {
        type: "array",
        items: { type: "string" },
        description: "Env-var names whose values must be injected (asked masked, never stored).",
      },
      sudo: { type: "boolean", description: "True when the command uses sudo." },
      timeout_seconds: { type: "number", description: "Run timeout in seconds (core default: 600)." },
    },
    required: ["command"],
  },
  // Never readOnlyHint: true — that would make Codex skip approval entirely.
  annotations: { readOnlyHint: false, destructiveHint: true, idempotentHint: false, openWorldHint: true },
};

function parseArgs(a) {
  const e = a && typeof a === "object" && !Array.isArray(a) ? a : {};
  if (typeof e.command !== "string" || e.command.trim() === "") {
    return { error: "invalid input: command must be a non-empty string" };
  }
  let secretNames = [];
  if (e.secrets !== undefined) {
    if (!Array.isArray(e.secrets) || e.secrets.some((s) => typeof s !== "string")) {
      return { error: "invalid input: secrets must be an array of names (strings)" };
    }
    secretNames = e.secrets;
  }
  if (e.sudo !== undefined && typeof e.sudo !== "boolean") {
    return { error: "invalid input: sudo must be a boolean" };
  }
  let timeoutSeconds;
  if (e.timeout_seconds !== undefined) {
    if (typeof e.timeout_seconds !== "number" || !Number.isFinite(e.timeout_seconds) || e.timeout_seconds < 1) {
      return { error: "invalid input: timeout_seconds must be at least 1 second" };
    }
    timeoutSeconds = Math.floor(e.timeout_seconds);
  }
  return { command: e.command, secretNames, sudo: e.sudo === true, timeoutSeconds };
}

const textResult = (text, isError) => ({ content: [{ type: "text", text }], isError });

async function runTool(args, signal) {
  const p = parseArgs(args);
  if (p.error) return textResult(p.error, true);
  try {
    const { bin } = await findCore(process.env, { signal });
    const resp = await runExec(bin, buildRequest(p), signal);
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
        reply(id, { tools: [TOOL] });
        return;
      case "tools/call": {
        if (params?.name !== TOOL.name) {
          fail(id, -32602, `Unknown tool: ${String(params?.name)}`);
          return;
        }
        const controller = new AbortController();
        inflight.set(id, controller);
        const result = await runTool(params.arguments, controller.signal);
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
