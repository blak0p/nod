// Tests for the plugin through its public seam: tool registration (S1), the
// core request each tool builds, no OpenCode permission prompt (S4: nod's
// native window is the only approval), result pass-through and cancellation.
// The plugin module imports no @opencode/plugin package: core execution is an
// injected dep, so node --test needs no dependencies.

import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync, chmodSync, existsSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { readFileSync } from "node:fs";
import { createNodPlugin } from "../nod/src/plugin.js";
import { SpawnAbortedError, CoreNotFoundError } from "../nod/src/core.js";
import {
  CANCELLED_WHILE_RUNNING_MESSAGE,
  CANCELLED_NOTHING_RAN_MESSAGE,
} from "../nod/src/approval.js";

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Any = any;

const PKG_VERSION = JSON.parse(
  readFileSync(new URL("../package.json", import.meta.url), "utf8"),
).version;

const LOCATION_DIR = "/srv/proj";
const REASON = "restart nginx after the config change";
const SUDO_INPUT = { command: "systemctl restart nginx", reason: REASON };
const SECRETS_INPUT = {
  command: 'curl -H "Authorization: Bearer $API_TOKEN" x',
  reason: "check the API with the token",
  secrets: ["API_TOKEN"],
};

/**
 * Fake ctx with tool.transform and permission.{hook,assert,list,reply}. Any
 * permission use is recorded so tests can assert there is none (S4).
 */
function makeCtx(opts: { location?: { directory: string } | null; log?: string[] } = {}) {
  const registered: Any[] = [];
  const hooks: { name: string; cb: Any }[] = [];
  const log: string[] = opts.log ?? [];
  const assertCalls: Any[] = [];
  const replyCalls: Any[] = [];
  const location = opts.location === undefined ? { directory: LOCATION_DIR } : opts.location;
  const ctx = {
    ...(location ? { location } : {}),
    tool: {
      transform: (cb: Any) =>
        cb({ add: (tool: Any) => registered.push(tool), update: () => {}, remove: () => {} }),
    },
    permission: {
      hook: (name: string, cb: Any) => hooks.push({ name, cb }),
      assert: async (input: Any) => {
        assertCalls.push(input);
        log.push("permission.assert");
      },
      list: async () => {
        log.push("permission.list");
        return [];
      },
      reply: async (input: Any) => {
        log.push("permission.reply");
        replyCalls.push(input);
      },
    },
  };
  const tool = (name: string) => registered.find((t: Any) => t.name === name);
  return { ctx, registered, hooks, assertCalls, replyCalls, log, sudo: () => tool("nod_sudo"), secrets: () => tool("nod_secrets") };
}

/** Build deps with a scripted core; core actions append to the shared log. */
function makeDeps(
  opts: {
    runExec?: (bin: string, request: Any, signal?: Any) => Promise<Any>;
    findCore?: (env: Any, opts: Any) => Promise<{ bin: string }>;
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
        return { version: 2, ok: true, exit_code: 0, output: "hi\n" };
      }),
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
const run = (signal = new AbortController().signal) => EXEC_CTX(signal);

test("S1: setup registers exactly nod_sudo and nod_secrets with their schemas and no permission hook", () => {
  const h = makeCtx();
  const plugin = setupPlugin(h.ctx, makeDeps().deps);
  assert.equal(plugin.id, "nod");
  assert.deepEqual(h.registered.map((t: Any) => t.name).sort(), ["nod_secrets", "nod_sudo"]);
  const sudo = h.sudo();
  assert.deepEqual(Object.keys(sudo.input.properties).sort(), ["command", "reason", "timeout_seconds"]);
  assert.deepEqual(sudo.input.required.slice().sort(), ["command", "reason"]);
  assert.equal(sudo.input.properties.reason.type, "string");
  assert.equal(sudo.input.properties.reason.maxLength, 200);
  assert.match(sudo.description, /reason.*200 characters/);
  assert.match(sudo.description, /as root/);
  assert.match(sudo.description, /nod's native window/);
  const secrets = h.secrets();
  assert.deepEqual(Object.keys(secrets.input.properties).sort(), ["command", "reason", "secrets", "timeout_seconds"]);
  assert.deepEqual(secrets.input.required.slice().sort(), ["command", "reason", "secrets"]);
  assert.match(secrets.description, /reason.*200 characters/);
  assert.equal(secrets.input.properties.secrets.type, "array");
  assert.equal(secrets.input.properties.secrets.minItems, 1);
  assert.match(secrets.description, /environment variables/);
  assert.match(secrets.description, /never shown/);
  for (const tool of h.registered) {
    assert.equal(typeof tool.execute, "function");
    assert.equal(tool.input.additionalProperties, false);
    // Direct tools, not only reachable through Code Mode's execute.
    assert.equal(tool.options?.codemode, false);
  }
  // S4: no forced-ask permission.evaluate hook.
  assert.equal(h.hooks.length, 0);
});

test("S4: a call of either tool makes no OpenCode permission request", async () => {
  const h = makeCtx();
  const { deps, requests } = makeDeps({ log: h.log });
  setupPlugin(h.ctx, deps);
  await h.sudo().execute(SUDO_INPUT, run());
  await h.secrets().execute(SECRETS_INPUT, run());
  assert.equal(requests.length, 2);
  assert.equal(h.assertCalls.length, 0);
  assert.equal(h.replyCalls.length, 0);
  assert.deepEqual(h.log, ["findCore", "runExec", "findCore", "runExec"]);
});

test("S1: nod_sudo builds a v2 core request with sudo and no secrets", async () => {
  const h = makeCtx();
  const { deps, requests } = makeDeps();
  setupPlugin(h.ctx, deps);
  await h.sudo().execute({ ...SUDO_INPUT, timeout_seconds: 42 }, run());
  assert.deepEqual(requests, [
    {
      version: 2,
      adapter: { name: "opencode", version: PKG_VERSION },
      reason: REASON,
      command: "systemctl restart nginx",
      sudo: true,
      timeout_seconds: 42,
      cwd: LOCATION_DIR,
    },
  ]);
});

test("S1: nod_secrets builds a v2 core request with secret names only and no sudo", async () => {
  const h = makeCtx();
  const { deps, requests } = makeDeps();
  setupPlugin(h.ctx, deps);
  await h.secrets().execute({ ...SECRETS_INPUT, secrets: ["API_TOKEN", "API_TOKEN", "DB_PASS"], timeout_seconds: 7 }, run());
  assert.deepEqual(requests, [
    {
      version: 2,
      adapter: { name: "opencode", version: PKG_VERSION },
      reason: SECRETS_INPUT.reason,
      command: SECRETS_INPUT.command,
      secrets: ["API_TOKEN", "DB_PASS"],
      timeout_seconds: 7,
      cwd: LOCATION_DIR,
    },
  ]);
  for (const gone of ["collect_secrets", "collect_sudo_password", "sudo_password", "sudo"]) {
    assert.ok(!(gone in requests[0]), gone);
  }
});

test("S1: a missing core fails and nothing runs", async () => {
  const h = makeCtx();
  const { deps, requests } = makeDeps({
    log: h.log,
    findCore: async () => {
      h.log.push("findCore");
      throw new CoreNotFoundError();
    },
  });
  setupPlugin(h.ctx, deps);
  await assert.rejects(
    () => h.sudo().execute(SUDO_INPUT, run()),
    (err: unknown) => err instanceof CoreNotFoundError,
  );
  assert.deepEqual(h.log, ["findCore"]);
  assert.equal(requests.length, 0);
});

test("the core lookup is tied to context.signal", async () => {
  const h = makeCtx();
  const controller = new AbortController();
  let seen: Any;
  const { deps } = makeDeps({
    findCore: async (env: Any, opts: Any) => {
      seen = { env, opts };
      return { bin: "/fake/nod" };
    },
  });
  setupPlugin(h.ctx, deps);
  await h.sudo().execute(SUDO_INPUT, run(controller.signal));
  assert.equal(seen.opts.signal, controller.signal);
  assert.equal(seen.env, process.env);
});

test("cwd: the session directory is sent; a context directory wins; with none (or a relative one) the call is refused and nothing runs", async () => {
  const a = makeCtx();
  const da = makeDeps();
  setupPlugin(a.ctx, da.deps);
  await a.sudo().execute(SUDO_INPUT, run());
  assert.equal(da.requests[0].cwd, LOCATION_DIR);
  await a.sudo().execute(SUDO_INPUT, EXEC_CTX(new AbortController().signal, { directory: "/from-context" }));
  assert.equal(da.requests[1].cwd, "/from-context");
  // T8: `cwd` is NOT a tool argument — the schema keeps the exact two-tool
  // arguments (S1) and no caller supplies it (OpenCode passes the directory
  // through the context/session, never as a tool input). Protocol v2 requires
  // an absolute cwd: with no directory source the call is refused.
  const b = makeCtx({ location: null });
  const db = makeDeps();
  setupPlugin(b.ctx, db.deps);
  await assert.rejects(() => b.sudo().execute(SUDO_INPUT, run()), /absolute working directory/);
  assert.equal(db.requests.length, 0);
  await assert.rejects(
    () => a.sudo().execute(SUDO_INPUT, EXEC_CTX(new AbortController().signal, { directory: "relative/dir" })),
    /absolute working directory/,
  );
  assert.equal(da.requests.length, 2, "a relative cwd never reaches the core");
});

test("T8: a stray argument the tool does not declare is rejected and nothing runs", async () => {
  // sudo declares command + timeout_seconds: a stray `secrets` list must be
  // rejected, not silently dropped (the command would otherwise run as root
  // without the named secret).
  const a = makeCtx();
  const da = makeDeps({ log: a.log });
  setupPlugin(a.ctx, da.deps);
  await assert.rejects(
    () => a.sudo().execute({ ...SUDO_INPUT, secrets: ["API_TOKEN"] }, run()),
    (err: unknown) => err instanceof Error && err.message === "invalid input: unexpected argument: secrets",
  );
  // secrets declares command + secrets + timeout_seconds: a stray `sudo` flag
  // must be rejected, not silently dropped (the command would otherwise run
  // unelevated).
  const b = makeCtx();
  const db = makeDeps({ log: b.log });
  setupPlugin(b.ctx, db.deps);
  await assert.rejects(
    () => b.secrets().execute({ ...SECRETS_INPUT, sudo: true }, run()),
    (err: unknown) => err instanceof Error && err.message === "invalid input: unexpected argument: sudo",
  );
  // Several stray keys: all named, sorted.
  const c = makeCtx();
  const dc = makeDeps({ log: c.log });
  setupPlugin(c.ctx, dc.deps);
  await assert.rejects(
    () => c.sudo().execute({ command: "echo hi", reason: REASON, secrets: ["A"], sudo: true, cwd: "/tmp" }, run()),
    (err: unknown) => err instanceof Error && err.message === "invalid input: unexpected arguments: cwd, secrets, sudo",
  );
  for (const [h, d] of [[a, da], [b, db], [c, dc]] as const) {
    assert.equal(d.requests.length, 0, "no core request for an unexpected argument");
    assert.deepEqual(h.log, [], "no core probe either");
    assert.equal(h.assertCalls.length, 0, "no permission request either");
  }
});

test("the tool returns only the redacted output, exit code and ok flag (echo probe)", async () => {
  const h = makeCtx();
  const { deps } = makeDeps({
    runExec: async (_bin, request) => ({
      version: 2,
      ok: false,
      exit_code: 3,
      output: `token=[REDACTED] boom\nrequest=${JSON.stringify(request)}`,
      error: "",
    }),
  });
  setupPlugin(h.ctx, deps);
  const result = await h.secrets().execute(SECRETS_INPUT, run());
  const text = result.content.map((c: Any) => c.text).join("\n");
  assert.ok(text.includes("token=[REDACTED] boom"));
  assert.ok(text.includes("failed (exit 3)"));
  assert.ok(text.includes('"secrets":["API_TOKEN"]'));
  assert.ok(!text.includes("s3cret"));
  assert.equal(result.metadata.ok, false);
  assert.equal(result.metadata.exit_code, 3);
});

test("abort while the command runs terminates the child and reports the cancellation", async () => {
  const controller = new AbortController();
  const h = makeCtx();
  const { deps } = makeDeps({
    runExec: (_bin, _request, signal) =>
      new Promise((_resolve, reject) => {
        const onAbort = () => reject(new Error("nod core run aborted"));
        if (signal?.aborted) return onAbort();
        signal?.addEventListener("abort", onAbort, { once: true });
        setTimeout(() => controller.abort(), 5);
      }),
  });
  setupPlugin(h.ctx, deps);
  await assert.rejects(
    () => h.sudo().execute(SUDO_INPUT, run(controller.signal)),
    (err: unknown) => err instanceof Error && err.message === CANCELLED_WHILE_RUNNING_MESSAGE,
  );
});

test("abort before anything was spawned reports that NOTHING ran", async () => {
  const controller = new AbortController();
  const h = makeCtx();
  const { deps, requests } = makeDeps({
    log: h.log,
    findCore: async () => {
      controller.abort();
      throw new SpawnAbortedError();
    },
  });
  setupPlugin(h.ctx, deps);
  await assert.rejects(
    () => h.sudo().execute(SUDO_INPUT, run(controller.signal)),
    (err: unknown) => err instanceof Error && err.message === CANCELLED_NOTHING_RAN_MESSAGE,
  );
  assert.equal(requests.length, 0);
  assert.ok(!h.log.includes("runExec"));
});

test("the real findCore honors NOD_BIN (integration)", async (t) => {
  if (process.platform === "win32") {
    t.skip("POSIX-only: the fake nod core is a shell script");
    return;
  }
  const dir = mkdtempSync(join(tmpdir(), "nod-plugin-findcore-"));
  const marker = join(dir, "invoked");
  const fakeNod = join(dir, "nod");
  writeFileSync(fakeNod, `#!/bin/sh\necho invoked >> "${marker}"\nif [ "$1" = "version" ]; then printf '%s\\n' '{"nod":"0.1.0","protocol":2}'; exit 0; fi\nexit 1\n`);
  chmodSync(fakeNod, 0o755);
  const saved = process.env.NOD_BIN;
  process.env.NOD_BIN = fakeNod;
  t.after(() => {
    if (saved === undefined) delete process.env.NOD_BIN;
    else process.env.NOD_BIN = saved;
    rmSync(dir, { recursive: true, force: true });
  });
  const h = makeCtx();
  const sent: Any[] = [];
  setupPlugin(h.ctx, {
    runExec: async (bin: string, request: Any) => {
      sent.push({ bin, request });
      return { version: 2, ok: true, exit_code: 0, output: "" };
    },
  });
  await h.sudo().execute(SUDO_INPUT, run());
  assert.ok(existsSync(marker), "the real findCore never invoked NOD_BIN");
  assert.equal(sent[0].bin, fakeNod);
});

test("invalid input is rejected before any core lookup or spawn, with no permission request", async () => {
  const sudoCases: [Any, RegExp][] = [
    [{ command: "echo hi", reason: REASON, timeout_seconds: 0 }, /at least 1/],
    [{ command: "echo hi", reason: REASON, timeout_seconds: "5" }, /at least 1/],
    [{ command: "echo hi", reason: REASON, cwd: 5 }, /unexpected argument: cwd/],
    [{ reason: REASON }, /non-empty string/],
    [{ command: "   ", reason: REASON }, /non-empty string/],
    [{ command: "echo hi" }, /reason is required/],
    [{ command: "echo hi", reason: "" }, /reason is required/],
    [{ command: "echo hi", reason: "a\nb" }, /one line without control/],
    [{ command: "echo hi", reason: "x".repeat(201) }, /over 200 characters/],
    [null, /expected an object/],
  ];
  const secretsCases: [Any, RegExp][] = [
    [{ command: "echo hi", reason: REASON, secrets: ["NOD_TOKEN"] }, /reserved/],
    [{ command: "echo hi", reason: REASON, secrets: ["bad-name"] }, /invalid secret name/],
    [{ command: "echo hi", reason: REASON, secrets: "API_TOKEN" }, /array of names/],
    [{ command: "echo hi", reason: REASON, secrets: [] }, /at least one secret name/],
    [{ command: "echo hi", reason: REASON }, /at least one secret name/],
    [{ command: "echo hi", reason: REASON, secrets: ["A"], timeout_seconds: 0 }, /at least 1/],
    [{ reason: REASON, secrets: ["API_TOKEN"] }, /non-empty string/],
    [{ command: "echo hi", secrets: ["API_TOKEN"] }, /reason is required/],
    [{ command: "  ", reason: REASON, secrets: ["API_TOKEN"] }, /non-empty string/],
  ];
  for (const [which, cases] of [["sudo", sudoCases], ["secrets", secretsCases]] as const) {
    for (const [input, pattern] of cases) {
      const h = makeCtx();
      const { deps, requests } = makeDeps({ log: h.log });
      setupPlugin(h.ctx, deps);
      await assert.rejects(
        () => h[which]().execute(input, run()),
        (err: unknown) => {
          assert.ok(err instanceof Error);
          assert.ok(pattern.test(err.message), `expected ${pattern} in: ${err.message}`);
          return true;
        },
        `${which} input ${JSON.stringify(input)}`,
      );
      assert.equal(h.assertCalls.length, 0);
      assert.equal(requests.length, 0);
      assert.deepEqual(h.log, []);
    }
  }
});


test("S2: a 200-character reason (counted in characters, not bytes) is accepted", async () => {
  const h = makeCtx();
  const { deps, requests } = makeDeps();
  setupPlugin(h.ctx, deps);
  await h.sudo().execute({ ...SUDO_INPUT, reason: "é".repeat(200) }, run());
  assert.equal(requests[0].reason, "é".repeat(200));
});

test("S1: a response of another version is refused naming what to update", async () => {
  const cases: [Any, RegExp[]][] = [
    [{ version: 1, ok: true, exit_code: 0, output: "" }, [/protocol 1/, /`nod update`/]],
    [{ version: 3, ok: true, exit_code: 0, output: "" }, [/protocol 3/, /opencode plugin add nod-opencode/]],
    [{ ok: true, exit_code: 0, output: "" }, [/protocol undefined/, /nod update/, /nod-opencode/]],
    [
      { version: 2, ok: false, exit_code: 0, output: "", error: "protocol mismatch: the adapter speaks protocol 1 and this core speaks protocol 2: update the nod adapter", error_code: "version_mismatch" },
      [/^protocol mismatch: the adapter speaks protocol 1/],
    ],
  ];
  for (const [resp, patterns] of cases) {
    const h = makeCtx();
    const { deps } = makeDeps({ runExec: async () => resp });
    setupPlugin(h.ctx, deps);
    await assert.rejects(
      () => h.sudo().execute(SUDO_INPUT, run()),
      (err: unknown) => {
        assert.ok(err instanceof Error);
        for (const p of patterns) assert.match(err.message, p);
        return true;
      },
    );
  }
});

test("S1/S2: error_code values surface as clear tool errors", async () => {
  const cases: [string, string, RegExp][] = [
    ["missing_reason", "reason is required", /^refused, nothing ran: reason is required.*at most 200 characters/],
    ["denied", "user denied", /^denied: the user denied the command.*nothing ran/],
    ["window_unavailable", "no webkit", /^nod's approval window could not open, nothing ran: no webkit/],
    ["timeout", "timed out", /^timeout: timed out/],
  ];
  for (const [error_code, error, pattern] of cases) {
    const h = makeCtx();
    const { deps } = makeDeps({
      runExec: async () => ({ version: 2, ok: false, exit_code: 0, output: "", error, error_code }),
    });
    setupPlugin(h.ctx, deps);
    await assert.rejects(
      () => h.sudo().execute(SUDO_INPUT, run()),
      (err: unknown) => err instanceof Error && pattern.test(err.message),
      error_code,
    );
  }
});

test("tool descriptions state the per-OS shell and secret syntax", async () => {
  const m = await import("../nod/src/plugin.js");
  assert.match(m.SECRETS_TOOL_DESCRIPTION, /\$env:NAME/);
  assert.match(m.SECRETS_TOOL_DESCRIPTION, /\$NAME/);
  assert.match(m.SECRETS_TOOL_INPUT_SCHEMA.properties.command.description, /\$env:NAME/);
  assert.match(m.SUDO_TOOL_DESCRIPTION, /PowerShell on Windows/);
});
