// Registration (S1/S5): exactly two tools, nod_sudo and nod_secrets, with
// their schemas. Pure module src/tools.ts takes the Pi API and the typebox
// `Type` builder by injection, so no Pi package is needed here.

import { test } from "node:test";
import assert from "node:assert/strict";
import { registerNodTools } from "../src/tools.ts";

// Minimal stand-in for typebox: the schema is the JSON-schema-like object.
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

test("registers exactly nod_sudo and nod_secrets (no nod_run)", () => {
  assert.deepEqual(register().map((t) => t.name), ["nod_sudo", "nod_secrets"]);
});

test("nod_sudo schema: command required, timeout_seconds optional, nothing else", () => {
  const t = register()[0];
  assert.deepEqual(Object.keys(t.parameters.properties), ["command", "timeout_seconds"]);
  assert.ok(!t.parameters.properties.command.optional);
  assert.ok(t.parameters.properties.timeout_seconds.optional);
});

test("nod_secrets schema: command and secrets required, timeout_seconds optional", () => {
  const t = register()[1];
  assert.deepEqual(Object.keys(t.parameters.properties), ["command", "secrets", "timeout_seconds"]);
  assert.ok(!t.parameters.properties.command.optional);
  assert.ok(!t.parameters.properties.secrets.optional);
  assert.equal(t.parameters.properties.secrets.type, "array");
  assert.equal(t.parameters.properties.secrets.minItems, 1);
  assert.ok(t.parameters.properties.timeout_seconds.optional);
});

test("descriptions tell the model what each tool is for", () => {
  const [sudo, secrets] = register();
  assert.match(sudo.description, /sudo/i);
  assert.match(sudo.description, /root/i);
  assert.match(secrets.description, /secret/i);
  assert.match(secrets.description, /\$NAME/);
  for (const t of [sudo, secrets]) {
    assert.equal(typeof t.execute, "function");
    assert.match(t.description, /normal shell tool|bash/i);
  }
});
