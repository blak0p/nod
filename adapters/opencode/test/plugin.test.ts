// S6 tests: the plugin itself (S1 registration, S2 create-before-spawn, S3
// out-of-band request, result pass-through, S4 abort). The plugin module
// imports no @opencode/plugin package: core execution and the approval form
// are injected deps, so node --test needs no dependencies.

import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync, chmodSync, existsSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createNodPlugin } from "../nod/src/plugin.js";
import { SpawnAbortedError } from "../nod/src/core.js";
import {
  CANCELLED_WHILE_WAITING_MESSAGE,
  CANCELLED_WHILE_RUNNING_MESSAGE,
  CANCELLED_NOTHING_RAN_MESSAGE,
} from "../nod/src/approval.js";
import { CoreNotFoundError } from "../nod/src/core.js";

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Any = any;

const TOOL_INPUT = { command: "echo hi" };
const LOCATION_DIR = "/srv/proj";

/**
 * Fake ctx with tool.transform and permission.{assert,list,reply}. Every
 * permission action is appended to the shared `log` so tests can assert
 * ordering against the core actions (findCore/runExec push into the same
 * log).
 */
function makeCtx(
  opts: {
    // Assert outcome: undefined resolves; an Error rejects with it; a
    // factory controls timing (e.g. hanging until the signal aborts).
    assertImpl?: (input: Any) => Promise<void>;
    location?: { directory: string } | null;
    log?: string[];
  } = {},
) {
  const registered: Any[] = [];
  const hooks: { name: string; cb: Any }[] = [];
  const log: string[] = opts.log ?? [];
  const assertCalls: Any[] = [];
  const replyCalls: Any[] = [];
  // Default: the session's location directory. Pass `location: null` for a
  // ctx without one (the explicit-undefined case is indistinguishable here).
  const location = opts.location === undefined ? { directory: LOCATION_DIR } : opts.location;
  const ctx = {
    ...(location ? { location } : {}),
    tool: {
      transform: (cb: Any) =>
        cb({
          add: (tool: Any) => registered.push(tool),
          update: () => {},
          remove: () => {},
        }),
    },
    permission: {
      hook: (name: string, cb: Any) => hooks.push({ name, cb }),
      assert: async (input: Any) => {
        assertCalls.push(input);
        log.push("permission.assert");
        if (opts.assertImpl) return opts.assertImpl(input);
        return undefined;
      },
      list: async (_input: Any) => {
        log.push("permission.list");
        // The lingering prompt of this call (msg_1/call_1), as the server
        // would still list it after a tool abort (it is never settled).
        return [
          {
            id: "per_1",
            action: "nod_run",
            source: { type: "tool", messageID: "msg_1", id: "call_1" },
          },
        ];
      },
      reply: async (input: Any) => {
        log.push("permission.reply");
        replyCalls.push(input);
      },
    },
  };
  return { ctx, registered, hooks, assertCalls, replyCalls, log };
}

/** Build deps with a scripted core; core actions append to the shared log. */
function makeDeps(
  opts: {
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    runExec?: (bin: string, request: Any, signal?: Any) => Promise<Any>;
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    findCore?: (env: Any, opts: Any) => Promise<{ bin: string }>;
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    sleep?: (ms: number) => Promise<void>;
    log?: string[];
  } = {},
) {
  const requests: Any[] = [];
  const log = opts.log ?? [];
  const deps = {
    findCore:
      opts.findCore ??
      (async (_env: Any, _opts: Any) => {
        log.push("findCore");
        return { bin: "/fake/nod" };
      }),
    runExec:
      opts.runExec ??
      (async (_bin: string, request: Any) => {
        log.push("runExec");
        requests.push(request);
        return { version: 1, ok: true, exit_code: 0, output: "hi\n" };
      }),
    sleep: opts.sleep ?? (async () => {}),
  };
  return { deps, requests, log };
}

function setupPlugin(ctx: Any, deps: Any) {
  const plugin = createNodPlugin(deps);
  plugin.setup(ctx);
  return plugin;
}

const EXEC_CTX = (signal: AbortSignal, extra: Any = {}) => ({
  sessionID: "ses_1",
  messageID: "msg_1",
  id: "call_1",
  agent: "build",
  signal,
  ...extra,
});

test("S1: setup registers the nod_run tool with the Pi-tool arguments and the always-ask evaluate hook", () => {
  const { ctx, registered, hooks } = makeCtx();
  const plugin = setupPlugin(ctx, makeDeps().deps);
  assert.equal(plugin.id, "nod");
  assert.equal(registered.length, 1);
  const tool = registered[0];
  assert.equal(tool.name, "nod_run");
  assert.ok(typeof tool.description === "string" && tool.description.length > 0);
  // Same arguments as the Pi tool: command, secrets (names), sudo, timeout_seconds.
  const props = tool.input.properties;
  assert.ok(props.command);
  assert.ok(props.secrets);
  assert.ok(props.sudo);
  assert.ok(props.timeout_seconds);
  assert.deepEqual(tool.input.required, ["command"]);
  assert.equal(typeof tool.execute, "function");
  // The evaluate hook (L2 «Ask every time»): forces ask for nod_run whatever
  // the evaluation says — an environment that resolves unknown actions to
  // allow must still prompt (observed live 2026-12-09).
  assert.equal(hooks.length, 1);
  assert.equal(hooks[0].name, "evaluate");
  const askEvent = { action: "nod_run", effect: "allow" };
  hooks[0].cb(askEvent);
  assert.equal(askEvent.effect, "ask");
  // Other actions are left untouched (configured rules keep their effect).
  const other = { action: "shell", effect: "deny" };
  hooks[0].cb(other);
  assert.equal(other.effect, "deny");
  const otherAsk = { action: "webfetch", effect: "ask" };
  hooks[0].cb(otherAsk);
  assert.equal(otherAsk.effect, "ask");
});

test("T3-bug: nod_run is registered with Code Mode disabled (direct tool, not only reachable via execute)", () => {
  // OpenCode v2.5.0: defaultCodeMode(tool) = tool.options?.codemode !== false
  // (packages/core/src/tool/runtime.ts:384). Without the option a Code Mode
  // agent reaches nod_run only inside the `execute` tool, and the approval
  // form never reaches the user (T3 bug report, 2026-12-09). With
  // options.codemode === false the tool is offered directly (tool.ts:637).
  const { ctx, registered } = makeCtx();
  setupPlugin(ctx, makeDeps().deps);
  assert.equal(registered.length, 1);
  assert.equal(registered[0].name, "nod_run");
  assert.equal(registered[0].options?.codemode, false, "nod_run must opt out of Code Mode");
});

test("S2: the core is located BEFORE the approval, and the approval settles before the core is spawned (shared event log ordering)", async () => {
  const { ctx, registered, log } = makeCtx();
  const { deps, requests } = makeDeps({ log });
  setupPlugin(ctx, deps);
  const result = await registered[0].execute(
    { command: "sudo rm -rf /x", secrets: ["API_TOKEN"], sudo: true, timeout_seconds: 30 },
    EXEC_CTX(new AbortController().signal),
  );
  assert.ok(result);
  assert.equal(requests.length, 1);
  // One shared log: core lookup first (a missing core fails before the user
  // is asked), then the permission prompt settles, then nod exec.
  assert.deepEqual(log, ["findCore", "permission.assert", "runExec"]);
});

test("S2: a missing core fails BEFORE the approval is asked and nothing runs", async () => {
  const { ctx, registered, log } = makeCtx();
  const { deps, requests } = makeDeps({
    log,
    findCore: async () => {
      log.push("findCore");
      throw new CoreNotFoundError();
    },
  });
  setupPlugin(ctx, deps);
  await assert.rejects(
    () => registered[0].execute(TOOL_INPUT, EXEC_CTX(new AbortController().signal)),
    (err: unknown) => {
      assert.ok(err instanceof CoreNotFoundError);
      return true;
    },
  );
  assert.deepEqual(log, ["findCore"]);
  assert.equal(requests.length, 0);
});

test("S4: the core lookup is tied to context.signal", async () => {
  const { ctx, registered } = makeCtx();
  const controller = new AbortController();
  let seen: Any;
  const { deps } = makeDeps({
    findCore: async (env: Any, opts: Any) => {
      seen = { env, opts };
      return { bin: "/fake/nod" };
    },
  });
  setupPlugin(ctx, deps);
  await registered[0].execute(TOOL_INPUT, EXEC_CTX(controller.signal));
  // The real findCore is (env, opts): signal binds to opts.signal, env to process.env.
  assert.equal(seen.opts.signal, controller.signal);
  assert.equal(seen.env, process.env);
});

test("S2: the assert carries the exact command, secret NAMES, sudo and folder — and NO save", async () => {
  const { ctx, registered, assertCalls } = makeCtx();
  const { deps } = makeDeps();
  setupPlugin(ctx, deps);
  await registered[0].execute(
    { command: "sudo rm -rf /x", secrets: ["API_TOKEN"], sudo: true, timeout_seconds: 30 },
    EXEC_CTX(new AbortController().signal),
  );
  assert.equal(assertCalls.length, 1);
  const input = assertCalls[0];
  assert.equal(input.sessionID, "ses_1");
  assert.equal(input.agent, "build");
  assert.deepEqual(input.source, { type: "tool", messageID: "msg_1", id: "call_1" });
  assert.equal(input.action, "nod_run");
  assert.deepEqual(input.resources, ["sudo rm -rf /x"]);
  assert.equal(input.metadata.required, true);
  assert.deepEqual(input.metadata.secrets, ["API_TOKEN"]);
  assert.equal(input.metadata.sudo, true);
  assert.equal(input.metadata.cwd, LOCATION_DIR);
  // "always" never persists a rule (S2/L4.4): no save in the request.
  assert.ok(!("save" in input));
  // The request never carries secret values — names only (S3).
  assert.ok(!JSON.stringify(input).includes("s3cret"));
});

test("S2: a declined assert (reject/dismiss) spawns nothing and the error propagates as-is", async () => {
  const declined = Object.assign(new Error("The user declined this tool call"), {
    name: "DeclinedError",
  });
  const { ctx, registered, log } = makeCtx({
    assertImpl: async () => {
      throw declined;
    },
  });
  const { deps, requests } = makeDeps({ log });
  setupPlugin(ctx, deps);
  await assert.rejects(
    () => registered[0].execute(TOOL_INPUT, EXEC_CTX(new AbortController().signal)),
    (err: unknown) => {
      // S2: permission errors propagate (not returned as tool output) — the
      // very same error the permission service produced.
      assert.equal(err, declined);
      return true;
    },
  );
  assert.equal(requests.length, 0);
  // The core lookup happens before the approval and once; a denial spawns
  // nothing, not even `nod exec`.
  assert.equal(log.filter((e) => e === "findCore").length, 1);
  assert.ok(!log.includes("runExec"));
});

test("S2: a rejection with feedback (opencode run auto-reject) propagates and spawns nothing", async () => {
  const corrected = Object.assign(
    new Error("This non-interactive run cannot ask the user for permission, so the request was rejected."),
    { name: "CorrectedError" },
  );
  const { ctx, registered } = makeCtx({
    assertImpl: async () => {
      throw corrected;
    },
  });
  const { deps, requests } = makeDeps();
  setupPlugin(ctx, deps);
  await assert.rejects(
    () => registered[0].execute(TOOL_INPUT, EXEC_CTX(new AbortController().signal)),
    (err: unknown) => {
      assert.equal(err, corrected);
      return true;
    },
  );
  assert.equal(requests.length, 0);
});

test("S2: two calls assert twice — nothing is remembered between calls", async () => {
  const { ctx, registered, assertCalls } = makeCtx();
  const { deps, requests } = makeDeps();
  setupPlugin(ctx, deps);
  const signal = new AbortController().signal;
  await registered[0].execute(TOOL_INPUT, EXEC_CTX(signal));
  await registered[0].execute(TOOL_INPUT, EXEC_CTX(signal));
  assert.equal(assertCalls.length, 2);
  assert.equal(requests.length, 2);
});

test("S3: the request carries collect_secrets/collect_sudo_password and never values", async () => {
  const { ctx, registered } = makeCtx();
  const { deps, requests } = makeDeps();
  setupPlugin(ctx, deps);
  await registered[0].execute(
    { command: "curl -H \"Authorization: Bearer $API_TOKEN\" x", secrets: ["API_TOKEN"], sudo: true, timeout_seconds: 42 },
    EXEC_CTX(new AbortController().signal),
  );
  assert.deepEqual(requests, [
    {
      version: 1,
      command: "curl -H \"Authorization: Bearer $API_TOKEN\" x",
      collect_secrets: ["API_TOKEN"],
      collect_sudo_password: true,
      timeout_seconds: 42,
      cwd: LOCATION_DIR,
    },
  ]);
  // No value-bearing fields ever exist: no `secrets` map, no `sudo_password`.
  for (const req of requests) {
    assert.ok(!("secrets" in req));
    assert.ok(!("sudo_password" in req));
  }
});

test("cwd: the session directory (ctx.location.directory) is what the request shows and sends", async () => {
  const { ctx, registered, assertCalls } = makeCtx();
  const { deps, requests } = makeDeps();
  setupPlugin(ctx, deps);
  await registered[0].execute(TOOL_INPUT, EXEC_CTX(new AbortController().signal));
  assert.equal(assertCalls[0].metadata.cwd, LOCATION_DIR);
  assert.equal(requests[0].cwd, LOCATION_DIR);
});

test("cwd: an execute-context directory field wins over ctx.location.directory", async () => {
  const { ctx, registered } = makeCtx();
  const { deps, requests } = makeDeps();
  setupPlugin(ctx, deps);
  await registered[0].execute(
    TOOL_INPUT,
    EXEC_CTX(new AbortController().signal, { directory: "/from-context" }),
  );
  assert.equal(requests[0].cwd, "/from-context");
});

test("cwd: with no location, an explicit cwd tool argument is used", async () => {
  const { ctx, registered } = makeCtx({ location: null });
  const { deps, requests } = makeDeps();
  setupPlugin(ctx, deps);
  await registered[0].execute(
    { command: "echo hi", cwd: "/from-input" },
    EXEC_CTX(new AbortController().signal),
  );
  assert.equal(requests[0].cwd, "/from-input");
});

test("cwd: with no directory source the request carries NO cwd (never the server's process.cwd())", async () => {
  const { ctx, registered } = makeCtx({ location: null });
  const { deps, requests } = makeDeps();
  setupPlugin(ctx, deps);
  await registered[0].execute(TOOL_INPUT, EXEC_CTX(new AbortController().signal));
  assert.ok(!("cwd" in requests[0]));
});

test("S1/S3: the tool returns only the redacted output, exit code and ok flag (echo probe)", async () => {
  const { ctx, registered } = makeCtx();
  // The fake core echoes the request back as its output: if the adapter ever
  // put a value into the request (or into the result), "s3cret" would surface
  // here — so the absence assertion below is not vacuous.
  const { deps } = makeDeps({
    runExec: async (_bin, request) => ({
      version: 1,
      ok: false,
      exit_code: 3,
      output: `token=[REDACTED] boom\nrequest=${JSON.stringify(request)}`,
      error: "",
    }),
  });
  setupPlugin(ctx, deps);
  const result = await registered[0].execute(
    { command: "curl -H \"Authorization: Bearer $API_TOKEN\" x", secrets: ["API_TOKEN"] },
    EXEC_CTX(new AbortController().signal),
  );
  // Redacted output passes through verbatim into model-visible content.
  const text = result.content.map((c: Any) => c.text).join("\n");
  assert.ok(text.includes("token=[REDACTED] boom"));
  assert.ok(text.includes("failed (exit 3)"));
  // The echoed request proves the pass-through channel works; the result and
  // the request carry no secret value and no value-bearing key.
  assert.ok(text.includes("collect_secrets"));
  assert.ok(!JSON.stringify(result).includes("s3cret"));
  assert.ok(!text.includes("s3cret"));
  assert.equal(result.metadata.ok, false);
  assert.equal(result.metadata.exit_code, 3);
});

test("S4: abort while the command runs terminates the child and reports the cancellation", async () => {
  const controller = new AbortController();
  const { ctx, registered } = makeCtx();
  const { deps } = makeDeps({
    runExec: (_bin, _request, signal) =>
      new Promise((_resolve, reject) => {
        const onAbort = () => {
          signal?.removeEventListener("abort", onAbort);
          reject(new Error("nod core run aborted"));
        };
        if (signal?.aborted) return onAbort();
        signal?.addEventListener("abort", onAbort, { once: true });
        setTimeout(() => controller.abort(), 5);
      }),
  });
  setupPlugin(ctx, deps);
  await assert.rejects(
    () => registered[0].execute(TOOL_INPUT, EXEC_CTX(controller.signal)),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_WHILE_RUNNING_MESSAGE);
      return true;
    },
  );
});

test("S4: abort while the prompt is pending spawns nothing, reports the waiting-cancellation, rejects the pending request", async () => {
  const controller = new AbortController();
  const sharedLog: string[] = [];
  const { ctx, registered, log, replyCalls } = makeCtx({
    log: sharedLog,
    // The server-side assert does not settle on tool abort (the pending
    // request is only forgotten, never rejected — v2.5.0 permission.ts), so
    // the adapter races the signal: the assert hangs here until aborted.
    assertImpl: () =>
      new Promise<void>(() => {
        setTimeout(() => controller.abort(), 5);
      }),
  });
  const { deps, requests } = makeDeps({ log: sharedLog });
  setupPlugin(ctx, deps);
  const promise = registered[0].execute(TOOL_INPUT, EXEC_CTX(controller.signal));
  await assert.rejects(
    () => promise,
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_WHILE_WAITING_MESSAGE);
      return true;
    },
  );
  // Best-effort cleanup of the lingering prompt; nothing runs afterwards.
  assert.ok(log.includes("permission.list"));
  assert.equal(replyCalls.length, 1);
  assert.equal(replyCalls[0].requestID, "per_1");
  assert.equal(replyCalls[0].decision, "reject");
  assert.equal(requests.length, 0);
  assert.equal(log.filter((e) => e === "findCore").length, 1);
  assert.ok(!log.includes("runExec"));
});

test("S4: an abort between the Run answer and the spawn reports that NOTHING ran", async () => {
  const controller = new AbortController();
  const { ctx, registered, log } = makeCtx();
  // The core lookup fails with the spawn-aborted error (the signal was
  // aborted after the Run answer but before anything was spawned).
  const { deps, requests } = makeDeps({
    log,
    findCore: async (_env: Any, _opts: Any) => {
      controller.abort();
      throw new SpawnAbortedError();
    },
  });
  setupPlugin(ctx, deps);
  await assert.rejects(
    () => registered[0].execute(TOOL_INPUT, EXEC_CTX(controller.signal)),
    (err: unknown) => {
      assert.ok(err instanceof Error);
      assert.equal(err.message, CANCELLED_NOTHING_RAN_MESSAGE);
      return true;
    },
  );
  assert.equal(requests.length, 0);
  assert.ok(!log.includes("runExec"));
});

test("S2: invalid input is rejected before any approval or core", async () => {
  const { ctx, registered, assertCalls, log } = makeCtx();
  const { deps, requests } = makeDeps({ log });
  setupPlugin(ctx, deps);
  await assert.rejects(() =>
    registered[0].execute(
      { secrets: ["X"] },
      EXEC_CTX(new AbortController().signal),
    ),
  );
  assert.equal(assertCalls.length, 0);
  assert.equal(requests.length, 0);
  assert.ok(!log.includes("findCore"));
});

test("the real findCore honors NOD_BIN and runs before the form (integration)", async (t) => {
  if (process.platform === "win32") {
    t.skip("POSIX-only: the fake nod core is a shell script");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-plugin-findcore-"));
  const marker = join(dir, "invoked");
  const fakeNod = join(dir, "nod");
  writeFileSync(fakeNod, `#!/bin/sh\necho invoked >> "${marker}"\nif [ "$1" = "version" ]; then echo '{"nod":"0.1.0","protocol":1}'; exit 0; fi\nexit 1\n`);
  chmodSync(fakeNod, 0o755);
  const saved = process.env.NOD_BIN;
  process.env.NOD_BIN = fakeNod;
  t.after(() => {
    if (saved === undefined) delete process.env.NOD_BIN;
    else process.env.NOD_BIN = saved;
    rmSync(dir, { recursive: true, force: true });
  });
  const declined = Object.assign(new Error("The user declined this tool call"), {
    name: "DeclinedError",
  });
  const { ctx, registered, assertCalls } = makeCtx({
    assertImpl: async () => {
      throw declined;
    },
  });
  // NO findCore injection: the real one runs; only runExec is stubbed.
  const deps = { runExec: async () => { throw new Error("must not run for a denied call"); } };
  setupPlugin(ctx, deps);
  await assert.rejects(
    () => registered[0].execute(TOOL_INPUT, EXEC_CTX(new AbortController().signal)),
    (err: unknown) => {
      assert.equal(err, declined);
      return true;
    },
  );
  // The real findCore invoked the NOD_BIN script (version probe), before the approval.
  assert.ok(existsSync(marker), "the real findCore never invoked NOD_BIN");
  assert.equal(assertCalls.length, 1, "the call proceeded to the approval");
});

test("validateInput: every rejection class fails closed before approval and core (R3-findcore-untested)", async () => {
  const cases: [Any, RegExp][] = [
    [{ command: "echo hi", secrets: ["NOD_TOKEN"] }, /reserved/],
    [{ command: "echo hi", secrets: ["bad-name"] }, /invalid secret name/],
    [{ command: "echo hi", secrets: "API_TOKEN" }, /array of names/],
    [{ command: "echo hi", sudo: "yes" }, /boolean/],
    [{ command: "echo hi", timeout_seconds: 0 }, /at least 1/],
    [{ command: "echo hi", timeout_seconds: "5" }, /at least 1/],
    [{ command: "echo hi", cwd: 5 }, /cwd must be a string/],
    [{ secrets: ["API_TOKEN"] }, /non-empty string/],
    [{ command: "   " }, /non-empty string/],
  ];
  for (const [input, pattern] of cases) {
    const { ctx, registered, assertCalls, log } = makeCtx();
    const { deps, requests } = makeDeps({ log });
    setupPlugin(ctx, deps);
    await assert.rejects(
      () => registered[0].execute(input, EXEC_CTX(new AbortController().signal)),
      (err: unknown) => {
        assert.ok(err instanceof Error);
        assert.ok(pattern.test(err.message), `expected ${pattern} in: ${err.message}`);
        return true;
      },
      `input ${JSON.stringify(input)}`,
    );
    // Fail closed: no approval, no core lookup, no spawn.
    assert.equal(assertCalls.length, 0);
    assert.equal(requests.length, 0);
    assert.deepEqual(log, []);
  }
});