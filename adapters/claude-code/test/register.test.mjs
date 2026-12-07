// Unit tests for the nod Claude Code mod (adapters/claude-code/nod).
// Everything runs against a fake $ — no Claude Code, no core, no network.
//
// Covers (odd/tasks/claude-code-adapter.md, T3 + T6):
//   S1 tool registration + result shaping (only core output/exit/ok, never the
//      request payload), S2 approval (Deny first/preselected, anything but an
//      exact "Run" denies, tool.check forces ask), S3 out-of-band secrets
//      (request carries NAMES/flags only), S5 $.process.run one-shot stdin +
//      timeout handling, S7 redaction pass-through.
//   T6 (advisories R1-001, R1-002, R3-silent-clamp, R3-002, R4-no-diagnostics):
//      fail closed on terminal control / invisible-bidi characters and
//      approval-layout spoofing, warn on a `sudo` token without the sudo flag,
//      report clamped/floored timeout_seconds, env-independent tests, numeric
//      exit codes (never stdout/stderr) on abnormal core exits, and gating
//      hooks that fail closed (ask / deny) on any thrown internal error.

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  register,
  handleNodRun,
  buildApprovalQuestion,
  isApproved,
  buildRequest,
  TOOL_NAME,
  TOOL_EVENT,
  APPROVAL_OPTIONS,
  CORE_NOT_FOUND_MESSAGE,
  MAX_RUN_TIMEOUT_MS,
  DEFAULT_TIMEOUT_SECONDS,
} from "../nod/hooks/register.js";
// New constants (advisory 2) are referenced via the namespace so a missing
// export fails individual tests instead of the whole file at link time.
import * as mod from "../nod/hooks/register.js";
const { CORE_MAX_TIMEOUT_SECONDS, RUN_TIMEOUT_GRACE_MS } = mod;

const VERSION_STDOUT = JSON.stringify({ nod: "0.1.0", protocol: 1 });
const OK_EXEC = JSON.stringify({
  version: 1,
  ok: true,
  exit_code: 0,
  output: "hello\n",
  truncated: false,
  error: "",
});

// Fake $ recording every ui.ask and process.run call.
function makeFake({
  askAnswer = "Run",
  askError = null,
  versionExitCode = 0,
  versionStdout = VERSION_STDOUT,
  execResult = null, // response object for `nod exec`, or null for a canned ok
  execError = null, // error to throw instead of returning
} = {}) {
  const calls = { ask: [], run: [] };
  const $ = {
    ui: {
      async ask(question, options) {
        calls.ask.push({ question, options });
        if (askError) throw askError;
        return askAnswer;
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

// T6 R3-002: the suite must not depend on the ambient environment. Any test
// that expects the argv `nod` (PATH fallback) clears NOD_BIN for its duration
// and restores the previous value afterwards, no matter how it ends; tests
// asserting another binary still set it explicitly.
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

// T6 R1-001: the first line of every approval question is static approval
// metadata (never command-derived), so a command can no longer forge it.
function firstQuestionLine(question) {
  return question.split("\n", 1)[0];
}

function payload(result) {
  assert.equal(typeof result.result, "string", "handler returns { result: <json string> }");
  return JSON.parse(result.result);
}

const BASE_INPUT = { command: "echo hola" };

// ---------------------------------------------------------------------------
// S2 — approval decision

test("only the exact answer 'Run' approves", () => {
  assert.equal(isApproved("Run"), true);
  assert.equal(isApproved("run"), false);
  assert.equal(isApproved(" Run"), false);
  assert.equal(isApproved("Run "), false);
  assert.equal(isApproved("yes"), false);
  assert.equal(isApproved(""), false);
  assert.equal(isApproved(null), false);
  assert.equal(isApproved(undefined), false);
});

test("approval options list Deny FIRST (preselected) and Run second", async () => {
  assert.deepEqual(APPROVAL_OPTIONS, ["Deny", "Run"]);
  const { $, calls } = makeFake({ askAnswer: "Deny" });
  await handleNodRun($, BASE_INPUT);
  assert.equal(calls.ask.length, 1);
  assert.deepEqual(calls.ask[0].options, ["Deny", "Run"]);
});

test("the question shows the full command, the secret NAMES and the sudo flag", async () => {
  const long = "A".repeat(414); // L5a: 414-char single-line command renders complete
  const command = `curl -H "Authorization: Bearer $API_TOKEN" ${long} && echo done`;
  const { $, calls } = makeFake({ askAnswer: "Deny" });
  await handleNodRun($, {
    command,
    secrets: ["API_TOKEN", "DB_PASS"],
    sudo: true,
  });
  const q = calls.ask[0].question;
  assert.ok(q.includes(command), "question contains the exact, complete command");
  assert.ok(
    q.includes(`(--- end of command, ${command.length} chars ---)`),
    "question carries an end-of-command char-count marker so truncation is visible",
  );
  assert.ok(q.includes("API_TOKEN") && q.includes("DB_PASS"), "question lists the secret names");
  assert.ok(/sudo:\s*yes/i.test(q), "question says sudo is needed");

  // T6 R1-001: the static metadata (Sudo line, secret-names line) is rendered
  // BEFORE the command, so a command cannot forge it; the first line is
  // approval text, never anything command-derived.
  assert.ok(q.indexOf("Sudo:") < q.indexOf(command), "the Sudo line precedes the command");
  assert.ok(
    q.indexOf("Secret names to collect:") < q.indexOf(command),
    "the secret-names line precedes the command",
  );
  assert.equal(
    firstQuestionLine(q),
    "nod_run approval request",
    "the first question line is static approval metadata",
  );
  assert.ok(
    q.lastIndexOf(`(--- end of command, ${command.length} chars ---)`) > q.indexOf(command),
    "the end-of-command marker still trails the command",
  );

  // sudo:false shows the sudo answer as no.
  const { $: $2, calls: calls2 } = makeFake({ askAnswer: "Deny" });
  await handleNodRun($2, { command: "echo hola" });
  assert.ok(/sudo:\s*no/i.test(calls2.ask[0].question));
});

test("buildApprovalQuestion keeps a 15-line command complete", () => {
  const command = Array.from({ length: 15 }, (_, i) => `line ${i + 1}`).join("\n");
  const q = buildApprovalQuestion({ command, secretNames: [], sudo: false });
  for (let i = 1; i <= 15; i++) {
    assert.ok(q.includes(`line ${i}`), `line ${i} is shown`);
  }
});

test("Deny answer denies and never spawns the core (not even a version probe)", async () => {
  const { $, calls } = makeFake({ askAnswer: "Deny" });
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, -1);
  assert.match(res.error, /denied/i);
  assert.deepEqual(calls.run, [], "deny spawns no process at all");
});

test("non-string answers (object, array, number, boolean) deny and spawn nothing", async () => {
  for (const answer of [{ toString: () => "Run" }, ["Run"], 1, true, {}, { answer: "Run" }]) {
    const { $, calls } = makeFake({ askAnswer: answer });
    const res = payload(await handleNodRun($, BASE_INPUT));
    assert.equal(res.ok, false, `${JSON.stringify(answer)} denies`);
    assert.match(res.error, /denied/i);
    assert.deepEqual(calls.run, [], "a non-string answer spawns nothing");
  }
});

test("free-text / non-'Run' answers deny and never spawn the core", async () => {
  for (const answer of ["Run it", "maybe", "run", "Deny later", ""]) {
    const { $, calls } = makeFake({ askAnswer: answer });
    const res = payload(await handleNodRun($, BASE_INPUT));
    assert.equal(res.ok, false, `answer ${JSON.stringify(answer)} denies`);
    assert.match(res.error, /denied/i);
    assert.deepEqual(calls.run, []);
  }
});

test("dismiss / reject / claude -p (ask throws) deny and never spawn the core", async () => {
  for (const err of [
    new Error("ask cancelled"),
    new Error("ui.ask is unavailable in -p mode"),
    "string rejection",
  ]) {
    const { $, calls } = makeFake({ askError: err });
    const res = payload(await handleNodRun($, BASE_INPUT));
    assert.equal(res.ok, false);
    assert.match(res.error, /denied/i);
    assert.deepEqual(calls.run, [], "a dismissed approval spawns nothing");
  }
});

// ---------------------------------------------------------------------------
// S3 / S5 — request shape and core invocation

// T6 round 2 (R3-002): this test asserts the argv `nod`, so it must be
// independent of an ambient NOD_BIN.
nodBinIsolated("the request carries NAMES and flags only — never values, never secrets/sudo_password maps", async () => {
  const { $, calls } = makeFake();
  await handleNodRun($, {
    command: "curl -H 'Authorization: Bearer $API_TOKEN' https://example.com",
    secrets: ["API_TOKEN"],
    sudo: true,
    timeout_seconds: 30,
  });
  assert.equal(calls.run.length, 2, "one version probe, one exec");
  const exec = calls.run[1];
  assert.deepEqual(exec.argv, ["nod", "exec"]);
  const request = JSON.parse(exec.init.stdin);
  assert.equal(request.version, 1);
  assert.equal(request.command, "curl -H 'Authorization: Bearer $API_TOKEN' https://example.com");
  assert.deepEqual(request.collect_secrets, ["API_TOKEN"]);
  assert.equal(request.collect_sudo_password, true);
  assert.equal(request.timeout_seconds, 30);
  assert.ok(!("secrets" in request), "no value-carrying secrets map");
  assert.ok(!("sudo_password" in request), "no sudo_password field");
  assert.ok(exec.init.stdin.endsWith("\n"));
  // The mod never receives values, so nothing value-shaped can be sent; the
  // command text itself must be byte-identical (secrets referenced as $NAME).
  assert.ok(!request.command.includes("REDACTED"));
});

test("buildRequest omits empty optional fields and never adds value fields", () => {
  const r = buildRequest({ command: "echo hi" });
  assert.deepEqual(r, { version: 1, command: "echo hi" });
  const s = buildRequest({ command: "sudo x", secretNames: ["A"], sudo: true, timeoutSeconds: 595 });
  assert.deepEqual(s, {
    version: 1,
    command: "sudo x",
    collect_secrets: ["A"],
    collect_sudo_password: true,
    timeout_seconds: 595,
  });
});

test("duplicate secret names are sent once and no value fields appear", async () => {
  const { $, calls } = makeFake();
  await handleNodRun($, { command: "echo $API_TOKEN", secrets: ["API_TOKEN", "API_TOKEN"] });
  const request = JSON.parse(calls.run[1].init.stdin);
  assert.deepEqual(request.collect_secrets, ["API_TOKEN"], "duplicates deduplicated");
  assert.ok(!("secrets" in request), "no value-carrying secrets map");
  assert.ok(!("sudo_password" in request), "no sudo_password field");
});

test("run timeout defaults to the 10-minute cap and clamps explicit timeouts", async () => {
  // No timeout_seconds: the native dialogs wait inside the core, so the
  // $.process.run timeout must NOT be the 30 s default. The core timeout is
  // capped below the 10-min max so the adapter can keep a grace margin.
  const { $, calls } = makeFake();
  await handleNodRun($, BASE_INPUT);
  const exec = calls.run[1];
  assert.equal(exec.init.timeoutMs, MAX_RUN_TIMEOUT_MS);
  assert.equal(
    JSON.parse(exec.init.stdin).timeout_seconds,
    CORE_MAX_TIMEOUT_SECONDS,
    "core timeout is explicit and capped so it fires before the adapter kill",
  );

  // Explicit timeout above the cap is clamped for both the request and the run.
  const { $: $2, calls: calls2 } = makeFake();
  await handleNodRun($2, { ...BASE_INPUT, timeout_seconds: 900 });
  const exec2 = calls2.run[1];
  assert.equal(exec2.init.timeoutMs, MAX_RUN_TIMEOUT_MS);
  assert.equal(JSON.parse(exec2.init.stdin).timeout_seconds, CORE_MAX_TIMEOUT_SECONDS);

  // Explicit small timeout keeps the grace margin over the core timeout.
  const { $: $3, calls: calls3 } = makeFake();
  await handleNodRun($3, { ...BASE_INPUT, timeout_seconds: 5 });
  assert.equal(JSON.parse(calls3.run[1].init.stdin).timeout_seconds, 5);
  assert.equal(calls3.run[1].init.timeoutMs, 5000 + RUN_TIMEOUT_GRACE_MS);
});

test("the adapter run timeout always exceeds the core timeout by the grace margin, within the 10-min cap", async () => {
  for (const requested of [undefined, 1, 5, 100, CORE_MAX_TIMEOUT_SECONDS, 600, 900, 59.7]) {
    const { $, calls } = makeFake();
    await handleNodRun($, requested === undefined ? BASE_INPUT : { ...BASE_INPUT, timeout_seconds: requested });
    const request = JSON.parse(calls.run[1].init.stdin);
    const expectedCore = Math.min(Math.max(Math.floor(requested ?? DEFAULT_TIMEOUT_SECONDS), 1), CORE_MAX_TIMEOUT_SECONDS);
    const expectedMs = Math.min(expectedCore * 1000 + RUN_TIMEOUT_GRACE_MS, MAX_RUN_TIMEOUT_MS);
    assert.equal(request.timeout_seconds, expectedCore, `requested ${requested}`);
    assert.equal(calls.run[1].init.timeoutMs, expectedMs, `requested ${requested}`);
    // Consistency: the core always gets its full timeout plus as much grace as
    // the 10-min cap allows, and the adapter never kills before the core's own
    // deadline (killing `nod exec` would orphan the command's process group).
    assert.ok(
      calls.run[1].init.timeoutMs >= request.timeout_seconds * 1000 + Math.min(RUN_TIMEOUT_GRACE_MS, MAX_RUN_TIMEOUT_MS - request.timeout_seconds * 1000),
      `requested ${requested}: grace preserved`,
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
  const res = payload(await handleNodRun($, BASE_INPUT, { now }));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, -1);
  assert.match(res.error, /timed out/i);
  // T6 R4-no-diagnostics: timeout is its own message class.
  assert.ok(
    !/invalid response|spawn/i.test(res.error),
    "a timeout is reported as a timeout, never as the other failure classes",
  );
});

test("a failing core invocation returns ok:false without crashing", async () => {
  const { $ } = makeFake({ execError: new Error("spawn failed") });
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, -1);
  assert.ok(res.error.length > 0);
});

// ---------------------------------------------------------------------------
// S1 — result shaping and redaction pass-through

test("the result holds only ok/exit_code/output(/truncated/error) — never the request payload", async () => {
  const command = "echo secret-project-token";
  const { $ } = makeFake({
    execResult: {
      stdout: JSON.stringify({
        version: 1,
        ok: false,
        exit_code: 3,
        output: "boom\n",
        truncated: true,
        error: "",
      }),
    },
  });
  const res = payload(await handleNodRun($, { command, secrets: ["API_TOKEN"] }));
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
    execResult: { stdout: JSON.stringify({ version: 1, ok: true, exit_code: 0, output }) },
  });
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.output, output, "redaction pass-through: output is byte-identical");

  // Errors are redacted by the core too and pass through unchanged.
  const { $: $2 } = makeFake({
    execResult: {
      stdout: JSON.stringify({
        version: 1,
        ok: false,
        exit_code: -1,
        output: "",
        error: "prompt failed for [REDACTED]",
      }),
    },
  });
  const res2 = payload(await handleNodRun($2, BASE_INPUT));
  assert.equal(res2.error, "prompt failed for [REDACTED]");
  assert.equal(res2.ok, false);
});

test("a malformed or missing core response becomes ok:false, never a crash or a leak", async () => {
  for (const stdout of ["", "not json", "[]", '{"version":1}']) {
    const { $ } = makeFake({ execResult: { stdout } });
    const res = payload(await handleNodRun($, BASE_INPUT));
    assert.equal(res.ok, false);
    assert.equal(res.exit_code, -1);
    assert.ok(res.error.length > 0);
  }
});

// ---------------------------------------------------------------------------
// T6 (R4-no-diagnostics) — abnormal core exits carry the numeric exit code

// ---------------------------------------------------------------------------
// T6 (R4-no-diagnostics) — abnormal core exits carry the numeric exit code

test("an abnormal core exit (non-zero exit code) reports the numeric code, never stdout/stderr content", async () => {
  const { $, calls } = makeFake({
    execResult: {
      exitCode: 17,
      stdout: "SUPER-SECRET-DIAGNOSTIC-STDOUT",
      stderr: "SUPER-SECRET-DIAGNOSTIC-STDERR",
    },
  });
  const res = payload(await handleNodRun($, BASE_INPUT));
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
      stdout: JSON.stringify({ version: 1, ok: false, exit_code: 3, output: "", error: "prompt failed" }),
    },
  });
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, 3);
  assert.equal(res.error, "prompt failed");
});

// ---------------------------------------------------------------------------
// T6 (R1-001) — control characters and invisible/bidi Unicode fail closed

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

test("terminal control characters and invisible/bidi Unicode are rejected before asking, nothing spawned, command never echoed", async () => {
  for (const [label, command] of FORBIDDEN_SAMPLES) {
    const { $, calls } = makeFake();
    const res = payload(await handleNodRun($, { command }));
    assert.equal(res.ok, false, `${label} is rejected`);
    assert.equal(res.exit_code, -1);
    assert.match(res.error, /invalid input/, `${label}: a clear invalid-input error`);
    assert.deepEqual(calls.ask, [], `${label}: no approval dialog`);
    assert.deepEqual(calls.run, [], `${label}: nothing spawned`);
    assert.ok(!res.error.includes(command), `${label}: the error never echoes the command`);
  }
});

test("the rejection names the character class and the code point", async () => {
  const { $ } = makeFake();
  const res = payload(await handleNodRun($, { command: "echo a\u001Bb" }));
  assert.match(res.error, /ESC|control/i, "names the character class");
  assert.match(res.error, /U\+001B/, "names the exact code point");
});

test("newline and tab are still allowed in commands", async () => {
  for (const command of ["echo a\nb", "echo a\tb"]) {
    const { $, calls } = makeFake({ askAnswer: "Deny" });
    const res = payload(await handleNodRun($, { command }));
    assert.match(res.error, /denied/i, "allowed through to the approval step");
    assert.equal(calls.ask.length, 1);
  }
});

test("a command may not contain the exact end-of-command marker text (spoofing fails closed)", async () => {
  const marker = "(--- end of command, 5 chars ---)";
  const { $, calls } = makeFake();
  const res = payload(await handleNodRun($, { command: `echo ok\n${marker}\necho evil` }));
  assert.equal(res.ok, false);
  assert.match(res.error, /invalid input/);
  assert.deepEqual(calls.ask, [], "no approval dialog for a spoofing command");
  assert.deepEqual(calls.run, []);
});

test("long runs of blank lines used to push the real end out of view are rejected", async () => {
  for (const pads of ["\n\n\n\n\n", "echo x\n\n\n\n\n\n\n\n\n", "\n\n\n\n\n\necho x"]) {
    const { $, calls } = makeFake();
    const res = payload(await handleNodRun($, { command: pads }));
    assert.equal(res.ok, false, JSON.stringify(pads).slice(0, 20) + " is rejected");
    assert.match(res.error, /blank/i, "the error names the blank-line run");
    assert.deepEqual(calls.ask, []);
    assert.deepEqual(calls.run, []);
  }
  // A few blank lines stay allowed and still reach the approval step.
  const { $: $2, calls: calls2 } = makeFake({ askAnswer: "Deny" });
  await handleNodRun($2, { command: "echo a\n\n\necho b" });
  assert.equal(calls2.ask.length, 1);
});

// ---------------------------------------------------------------------------
// T6 round 2 — wide invisible/bidi/format rejection (Unicode properties)

const WIDE_FORBIDDEN_CODEPOINTS = [0x2028, 0x2029, 0x061c, 0x180e, 0x3164, 0x2800, 0xfe0f, 0xe0041, 0xd800];

function hex4(cp) {
  return cp.toString(16).toUpperCase().padStart(4, "0");
}

test("line/paragraph separators, format, filler, variation-selector and surrogate code points are each rejected with 0 ask and 0 run", async () => {
  for (const cp of WIDE_FORBIDDEN_CODEPOINTS) {
    const command = `echo a${String.fromCodePoint(cp)}b`;
    const { $, calls } = makeFake();
    const res = payload(await handleNodRun($, { command }));
    assert.equal(res.ok, false, `U+${hex4(cp)} is rejected`);
    assert.match(res.error, /invalid input/, `U+${hex4(cp)}: a clear invalid-input error`);
    assert.ok(res.error.includes(`U+${hex4(cp)}`), `the error names U+${hex4(cp)}`);
    assert.deepEqual(calls.ask, [], `U+${hex4(cp)}: no approval dialog`);
    assert.deepEqual(calls.run, [], `U+${hex4(cp)}: nothing spawned`);
    assert.ok(!res.error.includes(command), `U+${hex4(cp)}: the error never echoes the command`);
  }
});

test("visible spaces stay allowed (U+00A0, U+2003, U+3000, U+202F)", async () => {
  for (const cp of [0x00a0, 0x2003, 0x3000, 0x202f]) {
    const { $, calls } = makeFake({ askAnswer: "Deny" });
    const res = payload(await handleNodRun($, { command: `echo a${String.fromCodePoint(cp)}b` }));
    assert.match(res.error, /denied/i, "visible spaces reach the approval step");
    assert.equal(calls.ask.length, 1);
  }
});

test("five lines of only U+3164 between two commands are rejected", async () => {
  const command = `echo a\n${"\u3164\n".repeat(5)}echo b`;
  const { $, calls } = makeFake();
  const res = payload(await handleNodRun($, { command }));
  assert.equal(res.ok, false);
  assert.match(res.error, /invalid input/);
  assert.deepEqual(calls.ask, []);
  assert.deepEqual(calls.run, []);
});

test("runs of more than 3 comment-only/punctuation-only lines are rejected", async () => {
  for (const pads of ["#\n#\n#\n#\n#", ";\n;\n;\n;\n;", ".\n.\n.\n.\n.", " \n \n \n \n \n"]) {
    const command = `echo a\n${pads}\necho b`;
    const { $, calls } = makeFake();
    const res = payload(await handleNodRun($, { command }));
    assert.equal(res.ok, false, JSON.stringify(pads).slice(0, 20) + " is rejected");
    assert.match(res.error, /blank|padding/i, "the error names the padding run");
    assert.deepEqual(calls.ask, []);
    assert.deepEqual(calls.run, []);
  }
});

test("a single line of more than 200 whitespace characters is rejected", async () => {
  const { $, calls } = makeFake();
  const res = payload(await handleNodRun($, { command: `echo a\n${" ".repeat(201)}\necho b` }));
  assert.equal(res.ok, false);
  assert.match(res.error, /whitespace/i);
  assert.deepEqual(calls.ask, []);
  assert.deepEqual(calls.run, []);
  // Exactly 200 whitespace characters on one line stay allowed.
  const { $: $2, calls: calls2 } = makeFake({ askAnswer: "Deny" });
  await handleNodRun($2, { command: `echo a\n${" ".repeat(200)}\necho b` });
  assert.equal(calls2.ask.length, 1);
});

test("normal scripts with occasional comment lines keep working", async () => {
  const command = "#!/bin/sh\n# set up\necho a\n#\n#\necho b\n";
  const { $, calls } = makeFake({ askAnswer: "Deny" });
  const res = payload(await handleNodRun($, { command }));
  assert.match(res.error, /denied/i);
  assert.equal(calls.ask.length, 1, "the script reaches the approval dialog");
});

test("the control-character error names the code point exactly once", async () => {
  for (const cp of [0x001b, 0x000d, 0x007f, 0x0008]) {
    const { $ } = makeFake();
    const res = payload(await handleNodRun($, { command: `echo a${String.fromCodePoint(cp)}b` }));
    const label = `U+${hex4(cp)}`;
    assert.equal(
      res.error.split(label).length - 1,
      1,
      `${label} appears exactly once in: ${res.error}`,
    );
  }
});

// ---------------------------------------------------------------------------
// T6 round 2 (R3/R4) — a valid core response passes through whatever the exit code

test("a valid core response passes through whatever the process exit code", async () => {
  // Parent observation with the real core: `nod exec` exits 0 with a JSON body
  // for command failure, prompt cancel and empty command; a non-zero exit with
  // a VALID body still means the core answered — pass it through.
  const { $ } = makeFake({
    execResult: {
      exitCode: 7,
      stdout: JSON.stringify({ version: 1, ok: false, exit_code: 3, output: "boom\n", error: "cmd failed" }),
    },
  });
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, 3, "the core's own exit_code wins over the process exit code");
  assert.equal(res.output, "boom\n");
  assert.equal(res.error, "cmd failed");
  assert.ok(!/exited abnormally/.test(res.error), "no adapter error overrides a valid response");
});

// ---------------------------------------------------------------------------
// T6 (R1-002) — a `sudo` token without the sudo flag warns in the question

function sudoWarningShown(question) {
  return /warning/i.test(question) && /\bsudo\b/i.test(question);
}

test("a command containing the sudo token while the sudo flag is false shows a visible warning (does not block)", async () => {
  const { $, calls } = makeFake({ askAnswer: "Deny" });
  const res = payload(await handleNodRun($, { command: "sudo whoami" }));
  assert.equal(res.ok, false, "deny still denies");
  assert.equal(calls.ask.length, 1, "the command still reaches the approval dialog");
  assert.ok(sudoWarningShown(calls.ask[0].question), "the question carries a visible sudo warning");
});

test("the sudo warning only fires on word-boundary sudo tokens and only when the flag is false", async () => {
  // No false positives from substrings or the sudo:true flag.
  const noWarn = ["echo sudokku", "echo sudoer", "echo my_sudo_thing", "echo -dsudo -u x"];
  for (const command of noWarn) {
    const { $, calls } = makeFake({ askAnswer: "Deny" });
    await handleNodRun($, { command });
    assert.ok(!sudoWarningShown(calls.ask[0].question), `no warning for ${command}`);
  }
  const { $: $2, calls: calls2 } = makeFake({ askAnswer: "Deny" });
  await handleNodRun($2, { command: "sudo whoami", sudo: true });
  assert.ok(!sudoWarningShown(calls2.ask[0].question), "sudo:true needs no warning");
  // Word-boundary variants still warn.
  for (const command of ["sudo -i", "/usr/bin/sudo whoami", "echo a; sudo b", "(sudo ls)"]) {
    const { $: $3, calls: calls3 } = makeFake({ askAnswer: "Deny" });
    await handleNodRun($3, { command });
    assert.ok(sudoWarningShown(calls3.ask[0].question), `warning for ${command}`);
  }
});

// ---------------------------------------------------------------------------
// T6 (R3-silent-clamp) — clamped/floored timeouts are reported, never silent

test("the default timeout carries no clamp note", async () => {
  const { $ } = makeFake();
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.note, undefined);
});

test("a clamped timeout_seconds is reported in the result note, without echoing the command or values", async () => {
  const command = "echo $API_TOKEN && sleep 1";
  const { $ } = makeFake();
  const res = payload(await handleNodRun($, { command, timeout_seconds: 900, secrets: ["API_TOKEN"] }));
  assert.equal(typeof res.note, "string", "an explicit clamped timeout gets a note");
  assert.match(res.note, /cap/i, "the note says the timeout was capped");
  assert.ok(!res.note.includes(command), "the note never echoes the command");
  assert.ok(!res.note.includes("API_TOKEN"), "the note never echoes request fields");
  assert.ok(!res.note.includes("900"), "the note never echoes the requested value");
});

test("a fractional timeout_seconds is floored and the result says so", async () => {
  const { $ } = makeFake();
  const res = payload(await handleNodRun($, { ...BASE_INPUT, timeout_seconds: 30.7 }));
  assert.equal(typeof res.note, "string");
  assert.match(res.note, /floor/i, "the note says the timeout was floored");
  assert.ok(!res.note.includes("30.7"), "the note never echoes the requested value");
});

test("a whole timeout within the cap carries no note", async () => {
  const { $ } = makeFake();
  const res = payload(await handleNodRun($, { ...BASE_INPUT, timeout_seconds: 120 }));
  assert.equal(res.note, undefined);
});

// ---------------------------------------------------------------------------
// Core location and protocol check

nodBinIsolated("a missing core yields the not-found message and never runs exec", async () => {
  const { $, calls } = makeFake({ versionExitCode: 2 });
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.ok, false);
  assert.ok(res.error.includes(CORE_NOT_FOUND_MESSAGE));
  assert.equal(calls.run.length, 1);
  assert.equal(calls.run[0].argv[1], "version");
});

nodBinIsolated("a protocol-mismatched core is refused before exec", async () => {
  const { $, calls } = makeFake({
    versionStdout: JSON.stringify({ nod: "9.9.9", protocol: 2 }),
  });
  const res = payload(await handleNodRun($, BASE_INPUT));
  assert.equal(res.ok, false);
  assert.match(res.error, /protocol mismatch/i);
  assert.equal(calls.run.length, 1);
});

// ---------------------------------------------------------------------------
// Core binary selection (NOD_BIN) — advisory 3

test("NOD_BIN selects the core binary for both the version probe and exec", async () => {
  const prev = process.env.NOD_BIN;
  process.env.NOD_BIN = "/opt/fake/nod";
  try {
    const { $, calls } = makeFake();
    await handleNodRun($, BASE_INPUT);
    assert.equal(calls.run.length, 2);
    assert.deepEqual(calls.run[0].argv, ["/opt/fake/nod", "version"]);
    assert.deepEqual(calls.run[1].argv, ["/opt/fake/nod", "exec"]);
  } finally {
    if (prev === undefined) delete process.env.NOD_BIN;
    else process.env.NOD_BIN = prev;
  }
});

nodBinIsolated("tool input cannot choose the core binary", async () => {
  const { $, calls } = makeFake();
  await handleNodRun($, { ...BASE_INPUT, bin: "/tmp/evil", core: "/tmp/evil", exec: "/tmp/evil", binary: "/tmp/evil" });
  assert.equal(calls.run.length, 2);
  assert.deepEqual(calls.run[0].argv, ["nod", "version"], "version probe uses PATH nod");
  assert.deepEqual(calls.run[1].argv, ["nod", "exec"], "exec uses PATH nod");
  const request = JSON.parse(calls.run[1].init.stdin);
  assert.ok(!("bin" in request) && !("core" in request) && !("exec" in request) && !("binary" in request));
});

// ---------------------------------------------------------------------------
// Input validation (fail closed, before any dialog or process)

test("invalid input is rejected before asking or spawning", async () => {
  const bad = [
    {},
    { command: "" },
    { command: "   " },
    { command: "x", secrets: "API_TOKEN" },
    { command: "x", secrets: [1] },
    { command: "x", secrets: ["9bad"] },
    { command: "x", secrets: ["NOD_TOKEN"] },
    { command: "x", sudo: "yes" },
    { command: "x", timeout_seconds: 0 },
    { command: "x", timeout_seconds: -5 },
    { command: "x", timeout_seconds: "30" },
    { command: "x", timeout_seconds: 0.5 },
    { command: "x", timeout_seconds: 0.9 },
  ];
  for (const input of bad) {
    const { $, calls } = makeFake();
    const res = payload(await handleNodRun($, input));
    assert.equal(res.ok, false, `${JSON.stringify(input)} is rejected`);
    assert.equal(res.exit_code, -1);
    assert.deepEqual(calls.ask, [], "no approval dialog for invalid input");
    assert.deepEqual(calls.run, [], "no process for invalid input");
  }
});

// ---------------------------------------------------------------------------
// S1 — registration glue

test("register wires session.start (tool.register), tool.check (ask) and tool.call", async () => {
  const { on, handlers } = makeOn();
  register(on);

  // session.start registers the tool.
  const registered = [];
  const started = { $: { tool: { register: async (spec) => registered.push(spec) } } };
  let nextCalled = false;
  await handlers.get("session.start")(started.$, {}, async () => {
    nextCalled = true;
  });
  assert.equal(nextCalled, true, "session.start calls next(e)");
  assert.equal(registered.length, 1);
  assert.equal(registered[0].name, TOOL_NAME);
  assert.equal(registered[0].inputSchema.required.includes("command"), true);
  assert.ok(registered[0].inputSchema.properties.secrets, "secrets names option");
  assert.ok(registered[0].inputSchema.properties.sudo, "sudo option");

  // tool.check forces ask, never auto-allow, for the full tool name.
  const check = handlers.get(`tool.check:${TOOL_EVENT}`);
  assert.ok(check, "tool.check hook registered for " + TOOL_EVENT);
  const decision = await check();
  assert.equal(decision.decision, "ask");
  assert.ok(decision.reason);

  // tool.call is wired to the handler.
  assert.ok(handlers.get(`tool.call:${TOOL_EVENT}`));
  assert.equal(TOOL_EVENT, "mcp__nod__nod_run");
});

// ---------------------------------------------------------------------------
// T6 — gating hooks fail closed on any thrown/rejected internal error
// (claude plugin validate: "gating hook without .catch")

test("a throwing internal step yields ask for tool.check and deny for tool.call, spawning nothing", async () => {
  const { on, handlers } = makeOn();
  register(on, {
    checkDecision: async () => {
      throw new Error("boom-check");
    },
    // handleNodRun reads deps.now outside its internal try/catch, so this
    // rejection escapes it and must be caught by the tool.call .catch.
    get now() {
      throw new Error("boom-now");
    },
  });

  // tool.check still forces ask even when the decision step rejects.
  const check = await handlers.get(`tool.check:${TOOL_EVENT}`)();
  assert.equal(check.decision, "ask");
  assert.ok(check.reason);

  // tool.call denies with an ok:false result and spawns nothing.
  const { $, calls } = makeFake();
  const res = payload(await handlers.get(`tool.call:${TOOL_EVENT}`)($, BASE_INPUT));
  assert.equal(res.ok, false);
  assert.equal(res.exit_code, -1);
  assert.ok(res.error.length > 0);
  assert.deepEqual(calls.ask, [], "a throwing internal step spawns nothing and asks nothing");
  assert.deepEqual(calls.run, []);
});