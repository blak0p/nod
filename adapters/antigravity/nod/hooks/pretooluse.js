#!/usr/bin/env node
// PreToolUse hook: force Antigravity to ask on every nod call.
//
// agy reads a missing decision as "allow" (hooks.md), so this hook never
// answers {}: a nod call gets force_ask (prompts even over a cached "Always
// allow"), a matched call that is clearly not nod gets the plain "ask" an MCP
// tool gets by default, and anything empty, unparseable or of unknown shape
// fails closed with force_ask. It never throws and always exits 0 with valid
// JSON, and answers on its own before agy's hook timeout (a failing or
// timed-out user hook fails OPEN).
const ASK = '{"decision":"force_ask","reason":"nod: the native dialog will show the full command"}';
const DEFER = '{"decision":"ask","reason":"nod hook: not a nod call"}';
const SELF_TIMEOUT_MS = 3000;

// isNodCall returns true (nod), false (clearly not nod) or null (unknown).
function isNodCall(raw) {
  let input;
  try {
    input = JSON.parse(raw);
  } catch {
    return null;
  }
  const call = input && typeof input === "object" ? input.toolCall : undefined;
  const name = call && typeof call === "object" ? call.name : undefined;
  if (typeof name !== "string" || name === "") return null;
  const n = name.toLowerCase();
  if (n.startsWith("mcp_nod_") || n.includes("nod_run")) return true;
  if (n === "call_mcp_tool") {
    const a = call.args;
    // Empty or non-object/non-string args are an unknown shape: fail closed.
    if (typeof a === "string" ? a.trim() === "" : !a || typeof a !== "object" || Object.keys(a).length === 0) {
      return null;
    }
    // Any mention of nod in the lazy call's arguments (server, tool, a JSON
    // string, other key spellings) is treated as a nod call: an extra prompt
    // for another server is harmless, a missed nod call is not.
    return /nod/i.test(typeof a === "string" ? a : JSON.stringify(a));
  }
  return false;
}

let done = false;
function finish(raw) {
  if (done) return;
  done = true;
  let out = ASK;
  try {
    if (raw !== null && isNodCall(raw) === false) out = DEFER;
  } catch {
    out = ASK;
  }
  process.stdout.on("error", () => process.exit(0));
  process.stdout.write(out + "\n", () => process.exit(0));
}

const chunks = [];
setTimeout(() => finish(null), SELF_TIMEOUT_MS).unref();
process.stdin.on("data", (c) => chunks.push(c));
process.stdin.on("error", () => finish(null));
process.stdin.on("end", () => finish(Buffer.concat(chunks).toString("utf8")));
