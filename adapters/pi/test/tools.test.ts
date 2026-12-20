// Registration: exactly two tools, nod_sudo and nod_secrets, each with a
// required `reason`. src/tools.ts takes the Pi API and the typebox `Type`
// builder by injection, so no Pi package is needed here.

import { test } from "node:test";
import assert from "node:assert/strict";
import { registerNodTools } from "../src/tools.ts";

const Type = {
  Object: (properties: Record<string, unknown>) => ({ type: "object", properties }),
  String: (o: object = {}) => ({ type: "string", ...o }),
  Number: (o: object = {}) => ({ type: "number", ...o }),
  Array: (items: unknown, o: object = {}) => ({ type: "array", items, ...o }),
  Optional: (s: object) => ({ ...s, optional: true }),
};

function register() {
  const tools: any[] = [];
  registerNodTools({ registerTool: (t: unknown) => tools.push(t) } as any, Type, {} as any);
  return tools;
}

test("registers exactly nod_sudo and nod_secrets", () => {
  assert.deepEqual(register().map((t) => t.name), ["nod_sudo", "nod_secrets"]);
});

test("nod_sudo schema: command and reason required, timeout_seconds optional", () => {
  const t = register()[0];
  assert.deepEqual(Object.keys(t.parameters.properties), ["command", "reason", "timeout_seconds"]);
  assert.ok(!t.parameters.properties.command.optional);
  assert.ok(!t.parameters.properties.reason.optional);
  assert.ok(t.parameters.properties.timeout_seconds.optional);
});

test("nod_secrets schema: command, reason and secrets required, timeout_seconds optional", () => {
  const t = register()[1];
  assert.deepEqual(Object.keys(t.parameters.properties), ["command", "reason", "secrets", "timeout_seconds"]);
  assert.ok(!t.parameters.properties.reason.optional);
  assert.ok(!t.parameters.properties.secrets.optional);
  assert.equal(t.parameters.properties.secrets.minItems, 1);
});

test("the reason is described: why the agent runs it, one line, at most 200 characters", () => {
  for (const t of register()) {
    const d = t.parameters.properties.reason.description;
    assert.match(d, /why/i);
    assert.match(d, /one line/i);
    assert.match(d, /200/);
    assert.equal(t.parameters.properties.reason.type, "string");
  }
});

test("descriptions say what each tool is for and mention the reason, not the removed Pi modal", () => {
  const [sudo, secrets] = register();
  assert.match(sudo.description, /root/i);
  assert.match(secrets.description, /\$NAME/);
  for (const t of [sudo, secrets]) {
    assert.equal(typeof t.execute, "function");
    assert.match(t.description, /normal shell tool|bash/i);
    assert.match(t.description, /reason/i);
    const text = JSON.stringify([t.description, t.promptGuidelines, t.promptSnippet]);
    assert.ok(!/modal|typed into|masked field/i.test(text));
  }
});

test("tool descriptions state the per-OS shell and secret syntax", () => {
  const tools = register();
  const sec = tools.find((t) => t.name === "nod_secrets");
  const sudo = tools.find((t) => t.name === "nod_sudo");
  assert.match(sec.description, /\$env:NAME/);
  assert.match(sec.description, /\$NAME/);
  assert.match(sec.parameters.properties.command.description, /\$env:NAME/);
  assert.match(sudo.description, /PowerShell on Windows/);
});
