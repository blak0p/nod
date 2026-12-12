#!/usr/bin/env node
// PreToolUse hook: force Antigravity to ask on every nod call. Never throws,
// always exits 0 with valid JSON (a failing user hook fails OPEN).
const ASK = '{"decision":"force_ask","reason":"nod: the native dialog will show the full command"}';

function isNodCall(raw) {
  let input;
  try {
    input = JSON.parse(raw);
  } catch {
    return /nod/i.test(raw);
  }
  const call = input && typeof input === "object" ? input.toolCall : undefined;
  const name = call && typeof call === "object" ? call.name : undefined;
  if (typeof name !== "string") return /nod/i.test(raw);
  const n = name.toLowerCase();
  if (n.startsWith("mcp_nod_") || n.includes("nod_run")) return true;
  if (n === "call_mcp_tool") {
    const a = call.args;
    const server = a && typeof a === "object" ? (a.ServerName ?? a.serverName) : undefined;
    return typeof server === "string" && server.toLowerCase() === "nod";
  }
  return false;
}

const chunks = [];
process.stdin.on("data", (c) => chunks.push(c));
process.stdin.on("error", () => finish(""));
process.stdin.on("end", () => finish(Buffer.concat(chunks).toString("utf8")));

let done = false;
function finish(raw) {
  if (done) return;
  done = true;
  let out = "{}";
  try {
    if (isNodCall(raw)) out = ASK;
  } catch {
    out = ASK;
  }
  process.stdout.write(out + "\n", () => process.exit(0));
}
