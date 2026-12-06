import { test } from "node:test";
import assert from "node:assert/strict";
import { MaskedInput } from "../src/masked-input.ts";

interface Event {
  type: "submit" | "cancel";
  value?: string;
}

function make(label = "API_TOKEN") {
  const events: Event[] = [];
  const input = new MaskedInput({
    label,
    onSubmit: (value) => events.push({ type: "submit", value }),
    onCancel: () => events.push({ type: "cancel" }),
  });
  return { input, events };
}

function bullets(rendered: string): number {
  return (rendered.match(/•/g) ?? []).length;
}

test("typing appends one bullet per character and render never shows the value", () => {
  const { input } = make();
  input.handleInput("abc");
  const rendered = input.render(80).join("\n");
  assert.match(rendered, /API_TOKEN/);
  assert.equal(bullets(rendered), 3);
  assert.ok(!rendered.includes("abc"));
});

test("backspace deletes the last character", () => {
  const { input } = make();
  input.handleInput("abcd");
  input.handleInput("\x7f");
  const rendered = input.render(80).join("\n");
  assert.equal(bullets(rendered), 3);
  assert.ok(!rendered.includes("abcd"));
});

test("bracketed paste inserts the pasted text", () => {
  const { input, events } = make();
  input.handleInput("\x1b[200~tok\x1b[201~");
  input.handleInput("\r");
  assert.deepEqual(events, [{ type: "submit", value: "tok" }]);
});

test("a paste split across handleInput calls is still assembled", () => {
  const { input, events } = make();
  input.handleInput("\x1b[200~to");
  input.handleInput("k\x1b[201~");
  input.handleInput("\n");
  assert.deepEqual(events, [{ type: "submit", value: "tok" }]);
});

test("Enter with an empty value is ignored, then a value submits", () => {
  const { input, events } = make();
  input.handleInput("\r");
  assert.deepEqual(events, []);
  input.handleInput("x");
  input.handleInput("\r");
  assert.deepEqual(events, [{ type: "submit", value: "x" }]);
});

test("Escape cancels without submitting", () => {
  const { input, events } = make();
  input.handleInput("abc");
  input.handleInput("\x1b");
  assert.deepEqual(events, [{ type: "cancel" }]);
});

test("other key sequences (arrows) are ignored", () => {
  const { input, events } = make();
  input.handleInput("\x1b[A"); // up arrow
  input.handleInput("a");
  input.handleInput("\r");
  assert.deepEqual(events, [{ type: "submit", value: "a" }]);
});

test("after submit, further input is ignored", () => {
  const { input, events } = make();
  input.handleInput("ab\r");
  input.handleInput("more");
  input.handleInput("\r");
  assert.deepEqual(events, [{ type: "submit", value: "ab" }]);
});

test("render is truncated to the given width", () => {
  const { input } = make();
  input.handleInput("toolongvalue");
  const lines = input.render(6);
  assert.ok(lines.every((line) => line.length <= 6));
});
