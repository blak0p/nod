// Unit tests for the nod Claude Code mod (adapters/claude-code/nod).
// Everything runs against a fake $ — no Claude Code, no core, no network.
//
// Covers the split-nod-tools feature (odd/tasks/split-nod-tools.md, S1/S4/S5/S6):
//   S1 two tools (`nod_sudo`, `nod_secrets`) of the one `nod` plugin, with
//      their schemas; each tool builds the right core request.
//   S4 NO harness-side prompt: no `$.ui.ask` is ever called and no `tool.check`
//      hook is registered — nod's native window is the only approval.
//   S5 every existing gate still passes: fail-closed input validation (control /
//      bidi / invisible Unicode, marker/layout padding, secret-name rules,
//      reserved NOD_ prefix, timeout floor/cap), core discovery/version check,
//      result shaping, timeout consistency and the no-diagnostics rules.
//   S6 docs are updated separately; these tests pin the behaviour they describe.
//
// The removed chat-approval tests (isApproved, Deny-first option order,
// buildApprovalQuestion content, deny-on-dismiss/free-text/non-interactive, and
// the `sudo`-token warning line) tested a feature that no longer exists; their
// underlying concern (the exact command reaches the core, names/flags only,
// fail-closed before anything spawns) is covered by the request-shape and
// rejection tests below.

import { test } from "node:test";
import assert from "node:assert/strict";
import { isAbsolute } from "node:path";
import {
  register,
  handleNodSudo,
  handleNodSecrets,
  buildRequest,
  SUDO_TOOL_NAME,
  SUDO_TOOL_EVENT,
  SECRETS_TOOL_NAME,
  SECRETS_TOOL_EVENT,
  CORE_NOT_FOUND_MESSAGE,
  MAX_RUN_TIMEOUT_MS,
  DEFAULT_TIMEOUT_SECONDS,
} from "../nod/hooks/register.js";
// New constants are referenced via the namespace so a missing export fails
// individual tests instead of the whole file at link time.
import * as mod from "../nod/hooks/register.js";
import { readFileSync } from "node:fs";
const PLUGIN_VERSION = JSON.parse(
  readFileSync(new URL("../nod/.claude-plugin/plugin.json", import.meta.url), "utf8"),
).version;
const ADAPTER = { name: "claude-code", version: PLUGIN_VERSION };
const { CORE_MAX_TIMEOUT_SECONDS, RUN_TIMEOUT_GRACE_MS, CORE_APPROVAL_TIMEOUT_MS } = mod;

const VERSION_STDOUT = JSON.stringify({ nod: "0.1.0", protocol: 2 });
const OK_EXEC = JSON.stringify({
  version: 2,
  ok: true,
  exit_code: 0,
  output: "hello\n",
  truncated: false,
  error: "",
});

// Fake $ recording every ui.ask and process.run call. There is NO approval
// step in the mod, so any ui.ask call is a design violation and throws loudly
// in addition to being recorded.
function makeFake({
  versionExitCode = 0,
  versionStdout = VERSION_STDOUT,
  execResult = null, // response object for `nod exec`, or null for a canned ok
  execError = null, // error to throw instead of returning
} = {}) {
  const calls = { ask: [], run: [] };
  const $ = {
    ui: {
      async ask() {
        calls.ask.push(true);
        throw new Error("ui.ask must never be called: nod's native window is the only approval");
      },
    },
    process: {
      async run(argv, init) {
        calls.run.push({ argv: [...argv], init });
        if (argv[1] === "version") {
          return { exitCode: versionExitCode, stdout: versionStdout, stderr: "" };
        }
        if (argv[1] === "exec") {
          if (execError) throw execError;
          if (execResult) {
            return { exitCode: 0, stderr: "", ...execResult };
          }
          return { exitCode: 0, stdout: OK_EXEC, stderr: "" };
        }
        throw new Error(`unexpected argv: ${argv.join(" ")}`);
      },
    },
  };
  return { $, calls };
}

// Fake `on` mirroring the Claude Code mod API: on(event, [matcher], hook)
// returns a registration whose single .catch(handler) installs the fail-closed
// fallback. The engine runs the hook; if it throws or rejects, the handler's
// value wins. Hooks registered without .catch (session.start) stay raw.
function makeOn() {
  const handlers = new Map();
  const on = (event, filterOrFn, maybeFn) => {
    const fn = typeof filterOrFn === "function" ? filterOrFn : maybeFn;
    const key = typeof filterOrFn === "function" ? event : `${event}:${filterOrFn.tool}`;
    const registration = {
      catch(handler) {
        handlers.set(
          key,
          async (...args) => {
            try {
              return await fn(...args);
            } catch {
              return handler();
            }
          },
        );
        return registration;
      },
    };
    handlers.set(key, fn);
    return registration;
  };
  return { on, handlers };
}

// The suite must not depend on the ambient environment. Any test that expects
// the argv `nod` (PATH fallback) clears NOD_BIN for its duration and restores
// the previous value afterwards, no matter how it ends.
function nodBinIsolated(name, fn) {
  test(name, async () => {
    const prev = process.env.NOD_BIN;
    try {
      delete process.env.NOD_BIN;
      await fn();
    } finally {
      if (prev === undefined) delete process.env.NOD_BIN;
      else process.env.NOD_BIN = prev;
    }
  });
}

function payload(result) {
  assert.equal(typeof result.result, "string", "handler returns { result: <json string> }");
  return JSON.parse(result.result);
}

const REASON = "install the package the build needs";
const SUDO_INPUT = { command: "echo hola", reason: REASON };
const SECRETS_INPUT = { command: "echo $API_TOKEN", reason: REASON, secrets: ["API_TOKEN"] };

// Both tools share the command validation, so command-level rejection and
// "reaches the core" cases run through both handlers. `nod_sudo` needs only a
// command; `nod_secrets` needs at least one secret name.
function toolInputs(command) {
  return [
    ["nod_sudo", handleNodSudo, { command, reason: REASON }],
    ["nod_secrets", handleNodSecrets, { command, reason: REASON, secrets: ["API_TOKEN"] }],
  ];
}

// Run a valid input through one handler and assert the core ran with no ask.
async function expectRuns(handler, input) {
  const { $, calls } = makeFake();
  const res = payload(await handler($, input));
  assert.deepEqual(calls.ask, [], "ui.ask is never called");
  assert.equal(calls.run.length, 2, "one version probe, one exec");
  return { res, calls, request: JSON.parse(calls.run[1].init.stdin) };
}

async function expectBothRun(command) {
  for (const [label, handler, input] of toolInputs(command)) {
    const { res } = await expectRuns(handler, input);
    assert.equal(res.ok, true, `${label}: the valid command reached the core and ran`);
  }
}

// A command-level rejection must fail closed through BOTH tools: nothing
// spawned, no ui.ask, and the error never echoes the command.
async function assertRejectedCommand(command, errorRe) {
  for (const [label, handler, input] of toolInputs(command)) {
    const { $, calls } = makeFake();
    const res = payload(await handler($, input));
    assert.equal(res.ok, false, `${label}: ${JSON.stringify(command).slice(0, 30)} is rejected`);
    assert.equal(res.exit_code, -1);
    if (errorRe) assert.match(res.error, errorRe, `${label}: a clear error class`);
    assert.deepEqual(calls.ask, [], `${label}: no ui.ask`);
    assert.deepEqual(calls.run, [], `${label}: nothing spawned`);
    if (command.trim() !== "") {
      assert.ok(!res.error.includes(command), `${label}: the error never echoes the command`);
    }
  }
}

// Tool-specific argument rejection: one handler, one input.
async function assertRejectedInput(handler, input, errorRe) {
  const { $, calls } = makeFake();
  const res = payload(await handler($, input));
  assert.equal(res.ok, false, `${JSON.stringify(input)} is rejected`);
  assert.equal(res.exit_code, -1);
  if (errorRe) assert.match(res.error, errorRe);
  assert.deepEqual(calls.ask, [], "no ui.ask for invalid input");
  assert.deepEqual(calls.run, [], "no process for invalid input");
}

// ---------------------------------------------------------------------------
// S1 — registration exposes exactly the two tools, with no tool.check (S4)

test("register wires session.start (BOTH tools) and tool.call for each, and no tool.check", async () => {
  const { on, handlers } = makeOn();
  register(on);

  // session.start registers exactly nod_sudo and nod_secrets.
  const registered = [];
  const started = { $: { tool: { register: async (spec) => registered.push(spec) } } };
  let nextCalled = false;
  await handlers.get("session.start")(started.$, {}, async () => {
    nextCalled = true;
  });
  assert.equal(nextCalled, true, "session.start calls next(e)");
  assert.deepEqual(
    registered.map((r) => r.name).sort(),
    [SECRETS_TOOL_NAME, SUDO_TOOL_NAME].sort(),
    "exactly the two nod tools are registered",
  );

  const sudo = registered.find((r) => r.name === SUDO_TOOL_NAME);
  const secrets = registered.find((r) => r.name === SECRETS_TOOL_NAME);
  assert.equal(sudo.inputSchema.required.includes("command"), true);
  for (const tool of [sudo, secrets]) {
    assert.ok(tool.inputSchema.required.includes("reason"), `${tool.name}: reason is required`);
    assert.equal(tool.inputSchema.properties.reason.type, "string");
    assert.match(tool.inputSchema.properties.reason.description, /why/i);
    assert.match(tool.inputSchema.properties.reason.description, /200/);
    assert.match(tool.description, /reason/i);
  }
  assert.ok(sudo.inputSchema.properties.timeout_seconds, "nod_sudo has an optional timeout");
  assert.ok(!("secrets" in sudo.inputSchema.properties), "nod_sudo has no secrets argument");
  assert.ok(!("sudo" in sudo.inputSchema.properties), "nod_sudo has no sudo flag");
  assert.equal(secrets.inputSchema.required.includes("command"), true);
  assert.equal(secrets.inputSchema.required.includes("secrets"), true, "nod_secrets requires secrets");
  assert.equal(secrets.inputSchema.properties.secrets.type, "array");
  assert.equal(secrets.inputSchema.properties.secrets.minItems, 1, "at least one secret name");
  assert.ok(secrets.inputSchema.properties.timeout_seconds, "nod_secrets has an optional timeout");
  assert.equal(sudo.isDeferred, false);
  assert.equal(secrets.isDeferred, false);

  // S4: no tool.check hook for either tool.
  const checkKeys = [...handlers.keys()].filter((k) => k.startsWith("tool.check"));
  assert.deepEqual(checkKeys, [], "no tool.check hook is registered at all");

  // tool.call is wired for both full tool names.
  assert.ok(handlers.get(`tool.call:${SUDO_TOOL_EVENT}`), "nod_sudo tool.call");
  assert.ok(handlers.get(`tool.call:${SECRETS_TOOL_EVENT}`), "nod_secrets tool.call");
  assert.equal(SUDO_TOOL_EVENT, "mcp__nod__nod_sudo");
  assert.equal(SECRETS_TOOL_EVENT, "mcp__nod__nod_secrets");
});

// ---------------------------------------------------------------------------
// S1/S5 — each registered tool.call hook routes to its OWN handler (T8
// follow-up): the nod_sudo event builds the collect_sudo_password request and
// the nod_secrets event builds the collect_secrets request, through the public
// register() seam with a fake $ (no Claude Code, no core).

test("register(): the nod_sudo tool.call hook routes to the sudo handler (collect_sudo_password)", async () => {
  const { on, handlers } = makeOn();
  register(on);
  const { $, calls } = makeFake();
  const res = payload(await handlers.get(`tool.call:${SUDO_TOOL_EVENT}`)($, SUDO_INPUT));
  assert.equal(res.ok, true, "the sudo hook ran its handler");
  assert.deepEqual(calls.ask, [], "no harness prompt");
  assert.equal(calls.run.length, 2);
  assert.deepEqual(calls.run[1].argv, ["nod", "exec"]);
  const request = JSON.parse(calls.run[1].init.stdin);
  assert.equal(request.sudo, true);
  assert.ok(!("secrets" in request), "the sudo hook never builds a secrets request");
});

test("register(): the nod_secrets tool.call hook routes to the secrets handler (collect_secrets)", async () => {
  const { on, handlers } = makeOn();
  register(on);
  const { $, calls } = makeFake();
  const res = payload(await handlers.get(`tool.call:${SECRETS_TOOL_EVENT}`)($, SECRETS_INPUT));
  assert.equal(res.ok, true, "the secrets hook ran its handler");
  assert.deepEqual(calls.ask, [], "no harness prompt");
  assert.equal(calls.run.length, 2);
  assert.deepEqual(calls.run[1].argv, ["nod", "exec"]);
  const request = JSON.parse(calls.run[1].init.stdin);
  assert.deepEqual(request.secrets, ["API_TOKEN"]);
  assert.ok(!("sudo" in request), "the secrets hook never builds a sudo request");
});

// ---------------------------------------------------------------------------
// S1 / S2 — each tool builds the right core request (names/flags only)

nodBinIsolated("nod_sudo builds a v2 sudo request: version, adapter, reason, command, cwd, sudo", async () => {
  const { calls, request } = await expectRuns(handleNodSudo, {
    command: "curl -H 'Authorization: Bearer $API_TOKEN' https://example.com",
    reason: REASON,
  });
  assert.deepEqual(calls.run[1].argv, ["nod", "exec"]);
  assert.deepEqual(request, {
    version: 2,
    adapter: ADAPTER,
    reason: REASON,
    command: "curl -H 'Authorization: Bearer $API_TOKEN' https://example.com",
    cwd: process.cwd(),
    sudo: true,
    timeout_seconds: CORE_MAX_TIMEOUT_SECONDS,
  });
  assert.ok(isAbsolute(request.cwd), "cwd is absolute");
  assertNoValueFields(request);
  assert.ok(calls.run[1].init.stdin.endsWith("\n"));
});

test("nod_secrets builds a v2 secrets request: names only, no sudo", async () => {
  const { request } = await expectRuns(handleNodSecrets, {
    command: "curl -H 'Authorization: Bearer $API_TOKEN' https://example.com",
    reason: REASON,
    secrets: ["API_TOKEN"],
    timeout_seconds: 30,
  });
  assert.deepEqual(request, {
    version: 2,
    adapter: ADAPTER,
    reason: REASON,
    command: "curl -H 'Authorization: Bearer $API_TOKEN' https://example.com",
    cwd: process.cwd(),
    secrets: ["API_TOKEN"],
    timeout_seconds: 30,
  });
  assertNoValueFields(request);
});

function assertNoValueFields(request) {
  for (const k of ["collect_secrets", "collect_sudo_password", "sudo_password"]) {
    assert.ok(!(k in request), `no ${k} field`);
  }
  if (request.secrets !== undefined) {
    assert.ok(Array.isArray(request.secrets) && request.secrets.every((n) => typeof n === "string"), "secrets are names only");
  }
}

test("buildRequest builds the v2 shape and omits empty optional fields", () => {
  const base = { reason: "why", cwd: "/work" };
  assert.deepEqual(buildRequest({ command: "echo hi", ...base }), {
    version: 2,
    adapter: ADAPTER,
    reason: "why",
    command: "echo hi",
    cwd: "/work",
  });
  assert.deepEqual(buildRequest({ command: "whoami", sudo: true, timeoutSeconds: 5, ...base }), {
    version: 2,
    adapter: ADAPTER,
    reason: "why",
    command: "whoami",
    cwd: "/work",
    sudo: true,
    timeout_seconds: 5,
  });
});

test("duplicate secret names are sent once", async () => {
  const { request } = await expectRuns(handleNodSecrets, {
    command: "echo $API_TOKEN",
    reason: REASON,
    secrets: ["API_TOKEN", "API_TOKEN"],
  });
  assert.deepEqual(request.secrets, ["API_TOKEN"], "duplicates deduplicated");
  assertNoValueFields(request);
});

// ---------------------------------------------------------------------------
// S4 — the mod never touches $.ui (nod's native window is the only approval)

test("the handlers never touch $.ui — a fake without ui still runs", async () => {
  const $ = {
    process: {
      async run(argv) {
        return argv[1] === "version"
          ? { exitCode: 0, stdout: VERSION_STDOUT, stderr: "" }
          : { exitCode: 0, stdout: OK_EXEC, stderr: "" };
      },
    },
  };
  const sudo = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(sudo.ok, true, "nod_sudo runs without a ui object");
  const secrets = payload(await handleNodSecrets($, SECRETS_INPUT));
  assert.equal(secrets.ok, true, "nod_secrets runs without a ui object");
});

// ---------------------------------------------------------------------------
// S5 — timeout handling: default cap, explicit clamp, grace margin, notes

test("the core approval-window limit is exported and fits the 10-min cap with the cap arithmetic", () => {
  // The core's approval dialog waits on its own fixed limit (promptTimeout in
  // core/runner/runner.go, 5 minutes) BEFORE the request's timeout_seconds
  // starts counting, so one core call can last up to dialog + command.
  assert.equal(CORE_APPROVAL_TIMEOUT_MS, 300_000);
  assert.equal(RUN_TIMEOUT_GRACE_MS, 5_000);
  // Cap = 10 min - approval window - grace margin, in whole seconds.
  assert.equal(
    CORE_MAX_TIMEOUT_SECONDS,
    (MAX_RUN_TIMEOUT_MS - CORE_APPROVAL_TIMEOUT_MS - RUN_TIMEOUT_GRACE_MS) / 1000,
  );
  assert.equal(CORE_MAX_TIMEOUT_SECONDS, 295);
});

test("run timeout defaults to the 10-minute cap and clamps explicit timeouts", async () => {
  // No timeout_seconds: the native dialogs wait inside the core, so the
  // $.process.run timeout must NOT be the 30 s default. The core timeout is
  // capped below the 10-min max so the dialog + command + grace fit.
  const { calls } = await expectRuns(handleNodSudo, SUDO_INPUT);
  assert.equal(calls.run[1].init.timeoutMs, MAX_RUN_TIMEOUT_MS);
  assert.equal(
    JSON.parse(calls.run[1].init.stdin).timeout_seconds,
    CORE_MAX_TIMEOUT_SECONDS,
    "the default core timeout is the cap: dialog (up to 300 s) + command (295 s) + grace fill the 10-min cap exactly",
  );

  // Explicit timeout above the cap is clamped for both the request and the run.
  const { calls: calls2 } = await expectRuns(handleNodSudo, { ...SUDO_INPUT, timeout_seconds: 900 });
  assert.equal(calls2.run[1].init.timeoutMs, MAX_RUN_TIMEOUT_MS);
  assert.equal(JSON.parse(calls2.run[1].init.stdin).timeout_seconds, CORE_MAX_TIMEOUT_SECONDS);

  // Explicit small timeout: the run timeout covers the approval window too —
  // dialog (up to 300 s) + command (5 s) + grace margin.
  const { calls: calls3 } = await expectRuns(handleNodSudo, { ...SUDO_INPUT, timeout_seconds: 5 });
  assert.equal(JSON.parse(calls3.run[1].init.stdin).timeout_seconds, 5);
  assert.equal(
    calls3.run[1].init.timeoutMs,
    5000 + CORE_APPROVAL_TIMEOUT_MS + RUN_TIMEOUT_GRACE_MS,
    "the run timeout covers the approval window, not just the command",
  );
});

test("the adapter run timeout always exceeds the core timeout by the grace margin, within the 10-min cap", async () => {
  for (const requested of [undefined, 1, 5, 100, CORE_MAX_TIMEOUT_SECONDS, 600, 900, 59.7]) {
    const { calls } = await expectRuns(
      handleNodSudo,
      requested === undefined ? SUDO_INPUT : { ...SUDO_INPUT, timeout_seconds: requested },
    );
    const request = JSON.parse(calls.run[1].init.stdin);
    const expectedCore = Math.min(
      Math.max(Math.floor(requested ?? DEFAULT_TIMEOUT_SECONDS), 1),
      CORE_MAX_TIMEOUT_SECONDS,
    );
    const expectedMs = Math.min(
      expectedCore * 1000 + CORE_APPROVAL_TIMEOUT_MS + RUN_TIMEOUT_GRACE_MS,
      MAX_RUN_TIMEOUT_MS,
    );
    assert.equal(request.timeout_seconds, expectedCore, `requested ${requested}`);
    assert.equal(calls.run[1].init.timeoutMs, expectedMs, `requested ${requested}`);
    // Consistency: the run timeout always covers the core's full worst case —
    // approval dialog (up to CORE_APPROVAL_TIMEOUT_MS) + command timeout + as
    // much grace as the 10-min cap allows — so the adapter never kills before
    // the core's own deadline (killing `nod exec` would orphan the command's
    // process group).
    assert.ok(
      calls.run[1].init.timeoutMs >=
        Math.min(
          request.timeout_seconds * 1000 +
            CORE_APPROVAL_TIMEOUT_MS +
            RUN_TIMEOUT_GRACE_MS,
          MAX_RUN_TIMEOUT_MS,
        ),
      `requested ${requested}: dialog + command + grace covered within the cap`,
    );
    assert.ok(calls.run[1].init.timeoutMs <= MAX_RUN_TIMEOUT_MS);
  }
});

test("a timed-out core run returns a clear ok:false result", async () => {
  const { $ } = makeFake({ execError: new Error("process run timed out") });
  // Fake monotonic clock: each call jumps 600 s, so elapsed >= timeoutMs.
  const now = (() => {
    let t = 0;
    return () => (t += 600_000);
  })();
  const res = payload(await handleNodSudo($, SUDO_INPUT, { now }));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, -1);
  assert.match(res.error, /timed out/i);
  // Timeout is its own message class, never the other failure classes.
  assert.ok(
    !/invalid response|spawn/i.test(res.error),
    "a timeout is reported as a timeout, never as the other failure classes",
  );
});

test("a failing core invocation returns ok:false without crashing", async () => {
  const { $ } = makeFake({ execError: new Error("spawn failed") });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, -1);
  assert.ok(res.error.length > 0);
});

// ---------------------------------------------------------------------------
// S1/S5 — result shaping and redaction pass-through

test("the result holds only ok/exit_code/output(/truncated/error) — never the request payload", async () => {
  const command = "echo secret-project-token";
  const { $ } = makeFake({
    execResult: {
      stdout: JSON.stringify({
        version: 2,
        ok: false,
        exit_code: 3,
        output: "boom\n",
        truncated: true,
        error: "",
      }),
    },
  });
  const res = payload(await handleNodSecrets($, { reason: REASON, command, secrets: ["API_TOKEN"] }));
  assert.deepEqual(Object.keys(res).sort(), ["exit_code", "ok", "output", "truncated"]);
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, 3);
  assert.equal(res.output, "boom\n");
  assert.equal(res.truncated, true);
  assert.ok(!JSON.stringify(res).includes(command), "result never echoes the command");
  assert.ok(!JSON.stringify(res).includes("API_TOKEN"), "result never echoes the request");
});

test("the core's redacted output passes through untouched", async () => {
  const output = "token=[REDACTED]\nother=[REDACTED]\ndone\n";
  const { $ } = makeFake({
    execResult: { stdout: JSON.stringify({ version: 2, ok: true, exit_code: 0, output }) },
  });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.output, output, "redaction pass-through: output is byte-identical");

  // Errors are redacted by the core too and pass through unchanged.
  const { $: $2 } = makeFake({
    execResult: {
      stdout: JSON.stringify({
        version: 2,
        ok: false,
        exit_code: -1,
        output: "",
        error: "prompt failed for [REDACTED]",
      }),
    },
  });
  const res2 = payload(await handleNodSudo($2, SUDO_INPUT));
  assert.equal(res2.error, "prompt failed for [REDACTED]");
  assert.equal(res2.ok, false);
});

test("a malformed or missing core response becomes ok:false, never a crash or a leak", async () => {
  for (const stdout of ["", "not json", "[]", '{"version":2}']) {
    const { $ } = makeFake({ execResult: { stdout } });
    const res = payload(await handleNodSudo($, SUDO_INPUT));
    assert.equal(res.ok, false);
    assert.equal(res.exit_code, -1);
    assert.ok(res.error.length > 0);
  }
});

// ---------------------------------------------------------------------------
// S5 — abnormal core exits carry the numeric exit code, never stdout/stderr

test("an abnormal core exit (non-zero exit code) reports the numeric code, never stdout/stderr content", async () => {
  const { $, calls } = makeFake({
    execResult: {
      exitCode: 17,
      stdout: "SUPER-SECRET-DIAGNOSTIC-STDOUT",
      stderr: "SUPER-SECRET-DIAGNOSTIC-STDERR",
    },
  });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.match(res.error, /exit code 17/, "the numeric exit code is in the error");
  assert.ok(
    !JSON.stringify(res).includes("SUPER-SECRET-DIAGNOSTIC"),
    "no stdout/stderr content ever reaches the result",
  );
  assert.equal(calls.run[1].argv[1], "exec");
});

test("a normal core exit whose response says ok:false passes through the core's own fields", async () => {
  // Exit code 0 + a well-formed response is the core's normal failure channel:
  // no adapter error is added and nothing leaks.
  const { $ } = makeFake({
    execResult: {
      stdout: JSON.stringify({ version: 2, ok: false, exit_code: 3, output: "", error: "prompt failed" }),
    },
  });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, 3);
  assert.equal(res.error, "prompt failed");
});

test("a valid core response passes through whatever the process exit code", async () => {
  // With the real core, `nod exec` exits 0 with a JSON body for command
  // failure, prompt cancel and empty command; a non-zero exit with a VALID body
  // still means the core answered — pass it through.
  const { $ } = makeFake({
    execResult: {
      exitCode: 7,
      stdout: JSON.stringify({ version: 2, ok: false, exit_code: 3, output: "boom\n", error: "cmd failed" }),
    },
  });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, 3, "the core's own exit_code wins over the process exit code");
  assert.equal(res.output, "boom\n");
  assert.equal(res.error, "cmd failed");
  assert.ok(!/exited abnormally/.test(res.error), "no adapter error overrides a valid response");
});

// ---------------------------------------------------------------------------
// S5 — control characters and invisible/bidi Unicode fail closed (both tools)

const FORBIDDEN_SAMPLES = [
  ["ESC (U+001B)", "echo \u001B[31mred\u001B[0m"],
  ["CR (U+000D)", "echo a\rb"],
  ["backspace (U+0008)", "rm\b\b\b\b rm -rf important"],
  ["NUL (U+0000)", "echo a\u0000b"],
  ["vertical tab (U+000B)", "echo a\u000Bb"],
  ["form feed (U+000C)", "echo a\u000Cb"],
  ["DEL (U+007F)", "echo a\u007Fb"],
  ["C1 U+009B", "echo a\u009Bb"],
  ["C1 U+0085", "echo a\u0085b"],
  ["ZWSP (U+200B)", "echo a\u200Bb"],
  ["LRM (U+200E)", "echo a\u200Eb"],
  ["RLM (U+200F)", "echo a\u200Fb"],
  ["LRE (U+202A)", "echo a\u202Ab"],
  ["PDF (U+202E)", "echo a\u202Eb"],
  ["word joiner (U+2060)", "echo a\u2060b"],
  ["bidi isolate (U+2066)", "echo a\u2066b"],
  ["BOM (U+FEFF)", "echo a\uFEFFb"],
  ["soft hyphen (U+00AD)", "echo a\u00ADb"],
];

test("terminal control characters and invisible/bidi Unicode are rejected before spawning, command never echoed", async () => {
  for (const [label, command] of FORBIDDEN_SAMPLES) {
    for (const [tool, handler, input] of toolInputs(command)) {
      const { $, calls } = makeFake();
      const res = payload(await handler($, input));
      assert.equal(res.ok, false, `${label} is rejected by ${tool}`);
      assert.equal(res.exit_code, -1);
      assert.match(res.error, /invalid input/, `${label}: a clear invalid-input error`);
      assert.deepEqual(calls.ask, [], `${label}: no ui.ask`);
      assert.deepEqual(calls.run, [], `${label}: nothing spawned`);
      assert.ok(!res.error.includes(command), `${label}: the error never echoes the command`);
    }
  }
});

test("the rejection names the character class and the code point", async () => {
  const { $ } = makeFake();
  const res = payload(await handleNodSudo($, { reason: REASON, command: "echo a\u001Bb" }));
  assert.match(res.error, /ESC|control/i, "names the character class");
  assert.match(res.error, /U\+001B/, "names the exact code point");
});

test("newline and tab are still allowed in commands", async () => {
  for (const command of ["echo a\nb", "echo a\tb"]) {
    await expectBothRun(command);
  }
});

// ---------------------------------------------------------------------------
// S5 — approval-layout spoofing still fails closed (marker + padding)

test("a command may not contain the exact end-of-command marker text (spoofing fails closed)", async () => {
  const marker = "(--- end of command, 5 chars ---)";
  await assertRejectedCommand(`echo ok\n${marker}\necho evil`, /invalid input/);
});

test("long runs of blank lines used to push the real end out of view are rejected", async () => {
  for (const pads of ["\n\n\n\n\n", "echo x\n\n\n\n\n\n\n\n\n", "\n\n\n\n\n\necho x"]) {
    await assertRejectedCommand(pads, /blank/i);
  }
  // A few blank lines stay allowed and still reach the core.
  await expectBothRun("echo a\n\n\necho b");
});

const WIDE_FORBIDDEN_CODEPOINTS = [0x2028, 0x2029, 0x061c, 0x180e, 0x3164, 0x2800, 0xfe0f, 0xe0041, 0xd800];

function hex4(cp) {
  return cp.toString(16).toUpperCase().padStart(4, "0");
}

test("line/paragraph separators, format, filler, variation-selector and surrogate code points are each rejected with 0 ask and 0 run", async () => {
  for (const cp of WIDE_FORBIDDEN_CODEPOINTS) {
    const command = `echo a${String.fromCodePoint(cp)}b`;
    for (const [tool, handler, input] of toolInputs(command)) {
      const { $, calls } = makeFake();
      const res = payload(await handler($, input));
      assert.equal(res.ok, false, `U+${hex4(cp)} is rejected by ${tool}`);
      assert.match(res.error, /invalid input/, `U+${hex4(cp)}: a clear invalid-input error`);
      assert.ok(res.error.includes(`U+${hex4(cp)}`), `the error names U+${hex4(cp)}`);
      assert.deepEqual(calls.ask, [], `U+${hex4(cp)}: no ui.ask`);
      assert.deepEqual(calls.run, [], `U+${hex4(cp)}: nothing spawned`);
      assert.ok(!res.error.includes(command), `U+${hex4(cp)}: the error never echoes the command`);
    }
  }
});

test("visible spaces stay allowed (U+00A0, U+2003, U+3000, U+202F)", async () => {
  for (const cp of [0x00a0, 0x2003, 0x3000, 0x202f]) {
    await expectBothRun(`echo a${String.fromCodePoint(cp)}b`);
  }
});

test("five lines of only U+3164 between two commands are rejected", async () => {
  await assertRejectedCommand(`echo a\n${"\u3164\n".repeat(5)}echo b`, /invalid input/);
});

test("runs of more than 3 comment-only/punctuation-only lines are rejected", async () => {
  for (const pads of ["#\n#\n#\n#\n#", ";\n;\n;\n;\n;", ".\n.\n.\n.\n.", " \n \n \n \n \n"]) {
    await assertRejectedCommand(`echo a\n${pads}\necho b`, /blank|padding/i);
  }
});

test("a single line of more than 200 whitespace characters is rejected", async () => {
  await assertRejectedCommand(`echo a\n${" ".repeat(201)}\necho b`, /whitespace/i);
  // Exactly 200 whitespace characters on one line stay allowed.
  await expectBothRun(`echo a\n${" ".repeat(200)}\necho b`);
});

test("normal scripts with occasional comment lines keep working", async () => {
  await expectBothRun("#!/bin/sh\n# set up\necho a\n#\n#\necho b\n");
});

test("the control-character error names the code point exactly once", async () => {
  for (const cp of [0x001b, 0x000d, 0x007f, 0x0008]) {
    const { $ } = makeFake();
    const res = payload(await handleNodSudo($, { reason: REASON, command: `echo a${String.fromCodePoint(cp)}b` }));
    const label = `U+${hex4(cp)}`;
    assert.equal(
      res.error.split(label).length - 1,
      1,
      `${label} appears exactly once in: ${res.error}`,
    );
  }
});

// ---------------------------------------------------------------------------
// S5 — clamp / floor notes are reported, never silent

test("the default timeout carries no clamp note", async () => {
  const { res } = await expectRuns(handleNodSudo, SUDO_INPUT);
  assert.equal(res.note, undefined);
});

test("a clamped timeout_seconds is reported in the result note, without echoing the command or values", async () => {
  const command = "echo $API_TOKEN && sleep 1";
  const { res } = await expectRuns(handleNodSecrets, {
    reason: REASON, command, timeout_seconds: 900, secrets: ["API_TOKEN"] });
  assert.equal(typeof res.note, "string", "an explicit clamped timeout gets a note");
  assert.match(res.note, /cap/i, "the note says the timeout was capped");
  assert.ok(!res.note.includes(command), "the note never echoes the command");
  assert.ok(!res.note.includes("API_TOKEN"), "the note never echoes request fields");
  assert.ok(!res.note.includes("900"), "the note never echoes the requested value");
});

test("a fractional timeout_seconds is floored and the result says so", async () => {
  const { res } = await expectRuns(handleNodSudo, { ...SUDO_INPUT, timeout_seconds: 30.7 });
  assert.equal(typeof res.note, "string");
  assert.match(res.note, /floor/i, "the note says the timeout was floored");
  assert.ok(!res.note.includes("30.7"), "the note never echoes the requested value");
});

test("a whole timeout within the cap carries no note", async () => {
  const { res, calls } = await expectRuns(handleNodSudo, { ...SUDO_INPUT, timeout_seconds: 120 });
  assert.equal(res.note, undefined);
  // 120 s command + the 300 s approval window + grace, within the 10-min cap.
  assert.equal(calls.run[1].init.timeoutMs, 120_000 + CORE_APPROVAL_TIMEOUT_MS + RUN_TIMEOUT_GRACE_MS);
});

// ---------------------------------------------------------------------------
// Core location and protocol check

nodBinIsolated("a missing core yields the not-found message and never runs exec", async () => {
  const { $, calls } = makeFake({ versionExitCode: 2 });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.ok(res.error.includes(CORE_NOT_FOUND_MESSAGE));
  assert.equal(calls.run.length, 1);
  assert.equal(calls.run[0].argv[1], "version");
});

nodBinIsolated("a protocol-mismatched core is refused before exec", async () => {
  const { $, calls } = makeFake({
    versionStdout: JSON.stringify({ nod: "9.9.9", protocol: 1 }),
  });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.match(res.error, /protocol mismatch/i);
  assert.equal(calls.run.length, 1);
});

// ---------------------------------------------------------------------------
// Core binary selection (NOD_BIN)

test("NOD_BIN selects the core binary for both the version probe and exec", async () => {
  const prev = process.env.NOD_BIN;
  process.env.NOD_BIN = "/opt/fake/nod";
  try {
    const { calls } = await expectRuns(handleNodSudo, SUDO_INPUT);
    assert.deepEqual(calls.run[0].argv, ["/opt/fake/nod", "version"]);
    assert.deepEqual(calls.run[1].argv, ["/opt/fake/nod", "exec"]);
  } finally {
    if (prev === undefined) delete process.env.NOD_BIN;
    else process.env.NOD_BIN = prev;
  }
});

nodBinIsolated("tool input cannot choose the core binary: stray keys are rejected and nothing runs", async () => {
  // T8: bin/core/exec/binary are not declared arguments — they are rejected
  // before any probe or spawn (they could never have chosen the binary, and
  // the rejection is now explicit instead of a silent drop).
  const { $, calls } = makeFake();
  const res = payload(await handleNodSudo($, {
    ...SUDO_INPUT,
    bin: "/tmp/evil",
    core: "/tmp/evil",
    exec: "/tmp/evil",
    binary: "/tmp/evil",
  }));
  assert.equal(res.ok, false);
  assert.match(res.error, /^invalid input: unexpected arguments: bin, binary, core, exec$/);
  assert.deepEqual(calls.ask, [], "nothing is asked");
  assert.deepEqual(calls.run, [], "nothing is spawned");
});

// ---------------------------------------------------------------------------
// S5 — argument validation (fail closed, before any process)

test("nod_secrets rejects an invalid or empty secrets list before spawning", async () => {
  const bad = [
    { command: "x" }, // secrets missing
    { command: "x", secrets: [] }, // at least one name
    { command: "x", secrets: "API_TOKEN" }, // not an array
    { command: "x", secrets: [1] }, // not a string entry
    { command: "x", secrets: ["9bad"] }, // leading digit
    { command: "x", secrets: ["A-B"] }, // invalid characters
    { command: "x", secrets: ["NOD_TOKEN"] }, // reserved prefix
  ];
  for (const input of bad) {
    await assertRejectedInput(handleNodSecrets, { reason: REASON, ...input }, /invalid input/i);
  }
});

test("T8: a stray argument the tool does not declare is rejected and nothing runs", async () => {
  // sudo declares command + timeout_seconds: a stray `secrets` list must be
  // rejected, not silently dropped (the command would otherwise run as root
  // without the named secret).
  await assertRejectedInput(
    handleNodSudo,
    { ...SUDO_INPUT, secrets: ["API_TOKEN"] },
    /^invalid input: unexpected argument: secrets$/,
  );
  // secrets declares command + secrets + timeout_seconds: a stray `sudo` flag
  // must be rejected, not silently dropped (the command would otherwise run
  // unelevated).
  await assertRejectedInput(
    handleNodSecrets,
    { ...SECRETS_INPUT, sudo: true },
    /^invalid input: unexpected argument: sudo$/,
  );
  // Several stray keys: all named, sorted.
  await assertRejectedInput(
    handleNodSudo,
    { command: "echo hi", reason: REASON, secrets: ["A"], sudo: true, cwd: "/tmp" },
    /^invalid input: unexpected arguments: cwd, secrets, sudo$/,
  );
});

test("nod_sudo rejects a bad command or timeout before spawning", async () => {
  const bad = [
    {},
    { command: "" },
    { command: "   " },
    { command: 5 },
    { command: "x", timeout_seconds: 0 },
    { command: "x", timeout_seconds: -5 },
    { command: "x", timeout_seconds: "30" },
    { command: "x", timeout_seconds: 0.5 },
    { command: "x", timeout_seconds: 0.9 },
  ];
  for (const input of bad) {
    await assertRejectedInput(handleNodSudo, { reason: REASON, ...input }, /invalid input/i);
  }
});

// ---------------------------------------------------------------------------
// S4/S5 — the tool.call hooks fail closed on any thrown/rejected internal error
// (claude plugin validate: "gating hook without .catch"). There is no
// tool.check hook to fail.

test("a throwing internal step yields a deny for each tool.call, spawning nothing and asking nothing", async () => {
  const { on, handlers } = makeOn();
  register(on, {
    // runNodHandler reads deps.now outside its internal try/catch, so this
    // rejection escapes it and must be caught by the tool.call .catch.
    get now() {
      throw new Error("boom-now");
    },
  });

  for (const [event, input] of [
    [SUDO_TOOL_EVENT, SUDO_INPUT],
    [SECRETS_TOOL_EVENT, SECRETS_INPUT],
  ]) {
    const { $, calls } = makeFake();
    const res = payload(await handlers.get(`tool.call:${event}`)($, input));
    assert.equal(res.ok, false, `${event}: fails closed`);
    assert.equal(res.exit_code, -1);
    assert.ok(res.error.length > 0);
    assert.deepEqual(calls.ask, [], `${event}: asks nothing`);
    assert.deepEqual(calls.run, [], `${event}: spawns nothing`);
  }
});

// ---------------------------------------------------------------------------
// T7 (R3-padding-false-positive) — closing-bracket/keyword stacks are not padding

test("T7: stacks of }, ), };, fi, done lines are NOT padding and reach the core", async () => {
  const cases = [
    // Deeply nested JSON in a heredoc: four consecutive closing-brace lines.
    ["cat <<'EOF' > cfg.json", "{", '  "a": {', '    "b": {', '      "c": {', '        "d": 1', "      }", "    }", "  }", "}", "EOF"].join("\n"),
    // JS object literal: closing-brace + `};` stack.
    ["cat <<'JS' > x.js", "module.exports = {", "  a: {", "    b: {", "      c: {", "        d: 1", "      }", "    }", "  }", "};", "JS"].join("\n"),
    // Shell function closers: nested `do`/`done` stacks ending in `}`.
    ["f() {", "  for i in 1 2; do", "    while true; do", "      echo go", "    done", "  done", "}"].join("\n"),
    // The literal stack named in the advisory.
    ["}", ")", "};", "fi", "done"].join("\n"),
  ];
  for (const command of cases) {
    await expectBothRun(command);
  }
});

test("T7: bracket lines next to a real padding run are still rejected", async () => {
  await assertRejectedCommand("echo a\n}\n\n\n\n\n\nfi", /blank|padding/i);
});

// ---------------------------------------------------------------------------
// T7 (R3-legit-format-chars) — ZWJ/ZWNJ/VS16 in legitimate visible text

test("T7: ZWJ between emoji, VS16 after an emoji base and ZWNJ between letters are allowed", async () => {
  const allowed = [
    ["ZWJ between two emoji (person + laptop)", "echo \u{1F468}\u{200D}\u{1F4BB}"],
    ["ZWJ family sequence", "echo \u{1F468}\u{200D}\u{1F469}\u{200D}\u{1F466}"],
    ["VS16 after an emoji base (heart)", "echo \u{2764}\u{FE0F}"],
    ["VS16 + ZWJ + emoji (heart fire)", "echo \u{2764}\u{FE0F}\u{200D}\u{1F525}"],
    // ZWNJ is allowed only between letters of scripts that use it
    // (Arabic/Persian, Indic) — never between Latin/ASCII letters.
    ["ZWNJ between Arabic-script letters", "echo \u0627\u200C\u0628"],
    ["ZWNJ between Devanagari letters", "echo \u0915\u200C\u0937"],
  ];
  for (const [label, command] of allowed) {
    for (const [tool, handler, input] of toolInputs(command)) {
      const { res } = await expectRuns(handler, input);
      assert.equal(res.ok, true, `${label}: reaches the core via ${tool}`);
    }
  }
});

test("T7: isolated/leading/repeated ZWJ/ZWNJ/VS16 and whitespace/punctuation neighbours are rejected", async () => {
  const rejected = [
    ["leading ZWJ", "\u200D echo hi"],
    ["ZWJ before whitespace", "echo \u{1F468}\u200D x"],
    ["ZWJ between a letter and an emoji", "echo a\u200D\u{1F468}"],
    ["repeated ZWJ", "echo \u{1F468}\u200D\u200D\u{1F4BB}"],
    ["leading ZWNJ", "\u200C echo hi"],
    ["ZWNJ next to punctuation", "echo a\u200C,b"],
    ["repeated ZWNJ", "echo a\u200C\u200Cb"],
    ["VS16 without an emoji base", "echo a\uFE0Fb"],
    ["leading VS16", "\uFE0F echo hi"],
    ["VS16 after whitespace", "echo \uFE0Fx"],
  ];
  for (const [label, command] of rejected) {
    await assertRejectedCommand(command, /invalid input/);
  }
});

test("T7: the format-character rejections are exact and name the code point", async () => {
  const exact = [
    ["\u200D echo hi", "invalid input: command contains ZWJ (U+200D) outside an emoji-to-emoji context; invisible and bidi characters are not allowed"],
    ["\u200C echo hi", "invalid input: command contains ZWNJ (U+200C) outside a letter-to-letter context in scripts that use ZWNJ; invisible and bidi characters are not allowed"],
    ["echo a\uFE0Fb", "invalid input: command contains VS16 (U+FE0F) without a preceding emoji base; invisible and bidi characters are not allowed"],
  ];
  for (const [command, message] of exact) {
    const { $, calls } = makeFake();
    const res = payload(await handleNodSudo($, { reason: REASON, command }));
    assert.equal(res.error, message);
    assert.deepEqual(calls.ask, []);
    assert.deepEqual(calls.run, []);
  }
});

// ---------------------------------------------------------------------------
// T7 (R1-001 / R1-inline-padding) — inline whitespace runs, tab-only lines,
// Unicode hyphen lookalike end markers

test("T7: inline whitespace runs longer than 40 inside a line with visible content are rejected", async () => {
  for (const command of [
    `echo ok${" ".repeat(41)}pushed`,
    `echo ok${"\t".repeat(41)}pushed`,
    `echo ok${" \t".repeat(21)}pushed`, // mixed space/tab run
  ]) {
    await assertRejectedCommand(command, /whitespace/i);
  }
});

test("T7: exactly 40 whitespace characters inside a line stay allowed", async () => {
  await expectBothRun(`echo ok${" ".repeat(40)}x`);
});

test("T7: the inline-whitespace error is exact", async () => {
  const { $, calls } = makeFake();
  const res = payload(await handleNodSudo($, { reason: REASON, command: `echo ok${" ".repeat(41)}x` }));
  assert.equal(
    res.error,
    "invalid input: command contains a run of more than 40 whitespace characters inside a line with visible content; inline whitespace padding is not allowed",
  );
  assert.deepEqual(calls.ask, []);
  assert.deepEqual(calls.run, []);
});

test("T7: lines of only tabs/whitespace count as padding", async () => {
  await assertRejectedCommand("echo a\n\t\n\t\n\t\n\t\n\t\necho b", /blank|padding/i);
});

test("T7: end-marker spoofing with Unicode hyphen lookalikes is refused after normalization", async () => {
  const prefixChars = "(--- end of command,";
  const lookalikes = ["\u2010", "\u2011", "\u2012", "\u2013", "\u2014", "\u2015", "\u2212", "\uFE58", "\uFE63", "\uFF0D"];
  for (const hyphen of lookalikes) {
    const spoof = prefixChars.split("").map((c) => (c === "-" ? hyphen : c)).join("");
    const command = `echo ok\n${spoof} 5 chars ---)\necho evil`;
    const label = `U+${hyphen.codePointAt(0).toString(16).toUpperCase()}`;
    await assertRejectedCommand(command, /end-of-command marker/i);
    // Re-assert the label is named for debuggability when a case regresses.
    const { $ } = makeFake();
    const res = payload(await handleNodSudo($, { reason: REASON, command }));
    assert.equal(res.ok, false, `lookalike ${label} is refused`);
  }
  // Fullwidth parentheses/comma fold to ASCII under NFKC, so those spoofs are
  // refused too.
  await assertRejectedCommand(
    `echo ok\n\uFF08--- end of command\uFF0C 5 chars ---\uFF09\necho evil`,
    /end-of-command marker/i,
  );
});

test("T7: legitimate Unicode dashes and hyphens in text are not refused", async () => {
  for (const command of ["echo caf\u00E9\u2013latte", "echo a\u2010b", "echo 2020\u20142026", "echo \u2212x"]) {
    await expectBothRun(command);
  }
});

// ---------------------------------------------------------------------------
// T7-verify (independent verifier, blockers F1/F2) — regressions pinned

test("T7-verify (S2, T7b): ZWNJ between ASCII/Latin letters is rejected before spawning", async () => {
  for (const command of ["curl https://exa\u200Cmple.com", "r\u200Cm -rf x", "echo $HO\u200CME"]) {
    await assertRejectedCommand(command, /ZWNJ/);
  }
});

test("T7-verify (S2, T7a/c): padding cannot be unbounded via brackets or punctuation-only lines", async () => {
  const pad = (line, n) => line.repeat(n);
  for (const command of [
    "echo a\n" + pad("}\n", 500) + "echo b",
    "echo a\n" + pad("\n\n\n}\n", 100) + "echo b",
    "echo a\n" + pad(":\n", 300) + "echo b",
    "echo a\n" + pad("-\n", 300) + "echo b",
    "echo a\n" + pad("//\n", 300) + "echo b",
    "echo a\n" + pad("#\n#\n#\n}\n", 100) + "echo b",
    "echo a" + pad(" ".repeat(40) + ";", 100) + "b",
  ]) {
    await assertRejectedCommand(command, /padding|blank|whitespace/i);
  }
});

test("T7-verify: backslash-only filler runs are rejected", async () => {
  await assertRejectedCommand("echo a\n" + "\\\n".repeat(300) + "echo b", /padding|blank/i);
});

test("T7-verify: closer stacks — up to 8 consecutive no-alphanumeric lines pass, the 9th is rejected", async () => {
  // Pure closers may extend a run beyond 3 up to the hard cap of 8; leading
  // whitespace, multiple brackets, trailing `;`/`,` and trailing spaces/tabs
  // still count as closers (so `\t}` and `})  ` lines pass within the cap).
  const allowed = [
    "echo a\n" + "}\n".repeat(8) + "echo b",
    "echo a\n" + "\t}\n".repeat(5) + "echo b",
    "echo a\n" + "})  \n".repeat(5) + "echo b",
    "echo a\n" + "];\n".repeat(8) + "echo b",
  ];
  for (const command of allowed) {
    await expectBothRun(command);
  }
  // 9 consecutive closers exceed the hard cap.
  await assertRejectedCommand("echo a\n" + "}\n".repeat(9) + "echo b", /padding/i);
  // A non-closer (blank/filler/bracket-open) line inside an extended run is
  // rejected even within the cap.
  await assertRejectedCommand(
    "echo a\n}".repeat(1) + "\n" + "}\n".repeat(4) + "\n:\n" + "}\n".repeat(3) + "echo b",
    /padding|blank/i,
  );
});

test("T7-verify: total whitespace per line beyond 200 is rejected only when whitespace dominates (A3)", async () => {
  // 211 single spaces spread over one content-dominated line ("word " × 210):
  // no consecutive run > 40 and whitespace is only ~20% of the line, so the
  // line is legitimate content and reaches the core. The spoofing shapes
  // (>200 ws AND >50% share) are covered in the T7-verify2 tests.
  await expectBothRun("echo " + "word ".repeat(210));
});

// ---------------------------------------------------------------------------
// T7-verify2 (re-verification false positives A1/A3)

test("T7-verify2 (T7a): a closer stack followed by a trailing newline is not padding", async () => {
  for (const command of [
    "echo a\n" + "}\n".repeat(4),
    "cat <<'EOF'\n{\"a\":{\"b\":{\"c\":{\"d\":1\n" + "}\n".repeat(5) + "EOF\n",
  ]) {
    await expectBothRun(command);
  }
});

test("T7-verify2: exactly one trailing empty line is ignored; two still count, and 9 closers + trailing newline stay rejected", async () => {
  // Two trailing empty lines: the ignored one plus one counted still exceeds
  // the closer-only extension (the counted "" is not a closer).
  await assertRejectedCommand("echo a\n}\n}\n}\n}\n\n", /padding|blank/i);
  // 9 closers + trailing newline: the cap rejects them regardless.
  await assertRejectedCommand("echo a\n" + "}\n".repeat(9), /padding/i);
});

test("T7-verify2 (T7a/c): the total-whitespace cap only rejects whitespace-dominated lines", async () => {
  // A long CONTENT line with ~250 single spaces (git add with 250 files) is
  // whitespace < 50% of the line and reaches the core.
  const gitAdd = "git add " + Array.from({ length: 250 }, (_, i) => "f" + i + ".txt").join(" ");
  await expectBothRun(gitAdd);

  // The whitespace-dominated spoof stays rejected: 100 × (40 spaces + ";")
  // is > 200 whitespace chars AND > 50% of the line.
  await assertRejectedCommand("echo a" + (" ".repeat(40) + ";").repeat(100) + "b", /whitespace/i);

  // Boundary: exactly 50% whitespace share is allowed; just over 50% is not;
  // exactly 200 whitespace chars is allowed regardless of share. The
  // whitespace is distributed (single spaces) so the >40 inline-run rule does
  // not fire first.
  const boundary = [
    ["w ".repeat(201), true], // 201 ws of 402 chars = exactly 50%: not > 50%
    [("w  ").repeat(101), false], // 202 ws of 303 chars > 50%: rejected
    ["w ".repeat(200), true], // 200 ws: the >200 rule does not fire
  ];
  for (const [command, expectedAllowed] of boundary) {
    const { $, calls } = makeFake();
    const res = payload(await handleNodSudo($, { reason: REASON, command }));
    assert.deepEqual(calls.ask, [], "ui.ask is never called");
    assert.equal(calls.run.length, expectedAllowed ? 2 : 0, JSON.stringify(command).slice(0, 30));
    if (!expectedAllowed) {
      assert.equal(res.ok, false);
      assert.match(res.error, /whitespace/i);
    }
  }
});

// ---------------------------------------------------------------------------
// S2 — the reason argument: required, one line, <= 200 code points, validated
// before any core call (nothing is probed or spawned).

const BAD_REASONS = [
  ["missing", undefined, /reason is required/],
  ["not a string", 5, /reason is required/],
  ["empty", "", /reason is required/],
  ["blank", "   ", /reason is required/],
  ["newline", "one\ntwo", /one line without control characters/],
  ["carriage return", "a\rb", /one line without control characters/],
  ["tab", "a\tb", /one line without control characters/],
  ["escape", "a\u001bb", /one line without control characters/],
  ["DEL", "a\u007fb", /one line without control characters/],
  ["C1", "a\u0085b", /one line without control characters/],
  ["too long", "x".repeat(201), /over 200 characters/],
  ["too long in code points", "😀".repeat(201), /over 200 characters/],
];

test("an invalid reason is refused for both tools before any core call, nothing run", async () => {
  for (const [name, handler, base] of [
    ["nod_sudo", handleNodSudo, { command: "echo hola" }],
    ["nod_secrets", handleNodSecrets, { command: "echo $T", secrets: ["T"] }],
  ]) {
    for (const [label, reason, re] of BAD_REASONS) {
      const input = reason === undefined ? { ...base } : { ...base, reason };
      const { $, calls } = makeFake();
      const res = payload(await handler($, input));
      assert.equal(res.ok, false, `${name}/${label}: refused`);
      assert.equal(res.exit_code, -1);
      assert.match(res.error, re, `${name}/${label}: ${res.error}`);
      assert.match(res.error, /one line of at most 200 characters/, `${name}/${label}: tells the agent what to write`);
      assert.deepEqual(calls.run, [], `${name}/${label}: no probe, no exec`);
      assert.deepEqual(calls.ask, []);
    }
  }
});

test("a reason of exactly 200 code points (astral included) is accepted and sent unchanged", async () => {
  for (const reason of ["x".repeat(200), "😀".repeat(200)]) {
    const { request } = await expectRuns(handleNodSudo, { command: "echo hola", reason });
    assert.equal(request.reason, reason);
  }
});

test("the reason is validated before the command and the secrets", async () => {
  const { $, calls } = makeFake();
  const res = payload(await handleNodSecrets($, { command: "x\u001by", secrets: ["9bad"] }));
  assert.match(res.error, /reason is required/);
  assert.deepEqual(calls.run, []);
});

// ---------------------------------------------------------------------------
// S1 — response handling (protocol v2)

const resp = (over) => ({
  stdout: JSON.stringify({ version: 2, ok: false, exit_code: -1, output: "", truncated: false, error: "", ...over }),
});

nodBinIsolated("a response with another protocol version is refused naming what to update", async () => {
  for (const [version, re] of [
    [1, /protocol 1.*speaks protocol 2.*nod update/s],
    [3, /protocol 3.*speaks protocol 2.*nod setup --agents claude-code/s],
    [undefined, /speaks protocol 2.*nod update.*nod setup --agents claude-code/s],
  ]) {
    const { $ } = makeFake({
      execResult: { stdout: JSON.stringify({ ...(version === undefined ? {} : { version }), ok: true, exit_code: 0, output: "ran\n" }) },
    });
    const res = payload(await handleNodSudo($, SUDO_INPUT));
    assert.equal(res.ok, false, `version ${version}`);
    assert.match(res.error, /^protocol mismatch: /);
    assert.match(res.error, re, res.error);
    assert.ok(!res.output, "the output of a mismatched response is not trusted");
  }
});

nodBinIsolated("a core older or newer than the adapter is refused at the version probe naming what to update", async () => {
  for (const [protocol, re] of [
    [1, /requires protocol 2.*reports protocol 1.*nod update/s],
    [3, /requires protocol 2.*reports protocol 3.*nod setup --agents claude-code/s],
  ]) {
    const { $, calls } = makeFake({ versionStdout: JSON.stringify({ nod: "x", protocol }) });
    const res = payload(await handleNodSudo($, SUDO_INPUT));
    assert.equal(res.ok, false);
    assert.match(res.error, re, res.error);
    assert.equal(calls.run.length, 1, "exec never runs");
  }
});

test("a core version_mismatch is relayed once, without a doubled prefix", async () => {
  for (const error of ["protocol mismatch: adapter speaks 1, core 2. Run `nod setup --agents claude-code`.", "adapter speaks 1, core wants 2"]) {
    const { $ } = makeFake({ execResult: resp({ error_code: "version_mismatch", error }) });
    const res = payload(await handleNodSudo($, SUDO_INPUT));
    assert.equal(res.ok, false);
    assert.equal(res.error.match(/protocol mismatch:/g).length, 1, res.error);
    assert.ok(res.error.includes(error.replace(/^protocol mismatch: /, "")));
  }
  const { $ } = makeFake({ execResult: resp({ error_code: "version_mismatch" }) });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.match(res.error, /nod update.*nod setup --agents claude-code/s, "names what to update when the core gives no text");
});

test("missing_reason, denied and window_unavailable are clear errors", async () => {
  let res = payload(await handleNodSudo(makeFake({ execResult: resp({ error_code: "missing_reason", error: "reason is empty" }) }).$, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.match(res.error, /^refused, nothing ran: reason is empty\. Call again with a one-line reason of at most 200 characters/);

  res = payload(await handleNodSudo(makeFake({ execResult: resp({ error_code: "denied", error: "denied by the user" }) }).$, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.error, "denied: the user denied the command in nod's window; nothing ran. (denied by the user)");

  res = payload(await handleNodSudo(makeFake({ execResult: resp({ error_code: "window_unavailable", error: "no webview runtime" }) }).$, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.error, "nod's approval window could not open, nothing ran: no webview runtime");
});

test("a core timeout keeps the output, exit code and truncation", async () => {
  const { $ } = makeFake({
    execResult: resp({ error_code: "timeout", error: "command timed out", exit_code: 124, output: "partial\n", truncated: true }),
  });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.equal(res.ok, false);
  assert.match(res.error, /^timeout: command timed out/);
  assert.equal(res.exit_code, 124);
  assert.equal(res.output, "partial\n");
  assert.equal(res.truncated, true);
});

test("an ordinary v2 result still passes through", async () => {
  const { $ } = makeFake({ execResult: resp({ ok: true, exit_code: 0, output: "fine\n" }) });
  const res = payload(await handleNodSudo($, SUDO_INPUT));
  assert.deepEqual(res, { ok: true, exit_code: 0, output: "fine\n" });
});

// ---------------------------------------------------------------------------
// S9 — the core window is the only approval: the adapter has no value
// collection or approval path of its own.

test("S9: the adapter source has no value-collection or approval path", async () => {
  const src = readFileSync(new URL("../nod/hooks/register.js", import.meta.url), "utf8");
  for (const re of [/collect_secrets/, /collect_sudo_password/, /sudo_password/, /\bui\.ask\b/, /zenity|kdialog|pinentry|osascript|askpass/i, /child_process/]) {
    assert.ok(!re.test(src.replace(/^\s*\/\/.*$/gm, "")), `register.js has no ${re}`);
  }
});

// HARD RULE: this suite never reaches a real core or a real dialog program;
// every core is the fake $ above. A real-window test must be opt-in.
test("the suite uses only fake cores: no real process is spawned", () => {
  const self = readFileSync(new URL(import.meta.url), "utf8");
  assert.ok(!/^import[^\n]*child_process/m.test(self));
});

// The mod host may not provide Node builtins: the mod imports none, so a
// missing builtin can never stop the plugin from loading (review R3-001).
test("the mod imports no Node builtin and its version matches plugin.json", () => {
  const self = readFileSync(new URL("../nod/hooks/register.js", import.meta.url), "utf8");
  assert.ok(!/^\s*import\b[^\n]*["']node:/m.test(self), "register.js imports a node: builtin");
  assert.equal(mod.ADAPTER_VERSION, PLUGIN_VERSION);
});

test("tool descriptions state the per-OS shell and secret syntax", async () => {
  const m = await import("../nod/hooks/register.js");
  assert.match(m.SECRETS_TOOL_DESCRIPTION, /\$env:NAME/);
  assert.match(m.SECRETS_TOOL_DESCRIPTION, /\$NAME/);
  assert.match(m.SUDO_TOOL_DESCRIPTION, /PowerShell on Windows/);
});
