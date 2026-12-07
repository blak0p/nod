import { test } from "node:test";
import assert from "node:assert/strict";
import {
  isKittyReleaseEvent,
  modalKeyFromKeyId,
  normalizeEscapeSequence,
} from "../src/keys.ts";

test("modalKeyFromKeyId maps Pi key ids to the modal's raw key tokens", () => {
  assert.equal(modalKeyFromKeyId("enter"), "\r");
  assert.equal(modalKeyFromKeyId("return"), "\r");
  assert.equal(modalKeyFromKeyId("escape"), "\x1b");
  assert.equal(modalKeyFromKeyId("esc"), "\x1b");
  assert.equal(modalKeyFromKeyId("tab"), "\t");
  assert.equal(modalKeyFromKeyId("shift+tab"), "\x1b[Z");
  assert.equal(modalKeyFromKeyId("up"), "\x1b[A");
  assert.equal(modalKeyFromKeyId("down"), "\x1b[B");
  assert.equal(modalKeyFromKeyId("left"), "\x1b[D");
  assert.equal(modalKeyFromKeyId("right"), "\x1b[C");
  assert.equal(modalKeyFromKeyId("pageUp"), "\x1b[5~");
  assert.equal(modalKeyFromKeyId("pageDown"), "\x1b[6~");
  assert.equal(modalKeyFromKeyId("backspace"), "\x7f");
});

test("modalKeyFromKeyId returns undefined for keys with no modal action", () => {
  assert.equal(modalKeyFromKeyId("a"), undefined);
  assert.equal(modalKeyFromKeyId("space"), undefined);
  assert.equal(modalKeyFromKeyId("ctrl+c"), undefined);
  assert.equal(modalKeyFromKeyId("home"), undefined);
});

test("isKittyReleaseEvent detects release events only", () => {
  assert.equal(isKittyReleaseEvent("\x1b[13;1:3u"), true);
  assert.equal(isKittyReleaseEvent("\x1b[9;1:3u"), true);
  assert.equal(isKittyReleaseEvent("\x1b[1;1:3A"), true);
  assert.equal(isKittyReleaseEvent("\x1b[13u"), false);
  assert.equal(isKittyReleaseEvent("\x1b[13;1:1u"), false);
  assert.equal(isKittyReleaseEvent("\r"), false);
  // Paste content is never a release, even if it contains ":3"-like text.
  assert.equal(isKittyReleaseEvent("\x1b[200~90:62:3F:A5\x1b[201~"), false);
});

test("normalizeEscapeSequence maps kitty CSI-u keys to legacy tokens", () => {
  assert.equal(normalizeEscapeSequence("\x1b[13u"), "\r"); // enter
  assert.equal(normalizeEscapeSequence("\x1b[27u"), "\x1b"); // escape
  assert.equal(normalizeEscapeSequence("\x1b[9u"), "\t"); // tab
  assert.equal(normalizeEscapeSequence("\x1b[9;2u"), "\x1b[Z"); // shift+tab
  assert.equal(normalizeEscapeSequence("\x1b[127u"), "\x7f"); // backspace
  assert.equal(normalizeEscapeSequence("\x1b[5~"), "\x1b[5~"); // pageUp (legacy)
  assert.equal(normalizeEscapeSequence("\x1b[6~"), "\x1b[6~"); // pageDown (legacy)
  assert.equal(normalizeEscapeSequence("\x1b[57421u"), "\x1b[5~"); // pageUp (kitty PUA)
  assert.equal(normalizeEscapeSequence("\x1b[57422u"), "\x1b[6~"); // pageDown (kitty PUA)
  assert.equal(normalizeEscapeSequence("\x1b[57419u"), "\x1b[A"); // up (kitty PUA)
  assert.equal(normalizeEscapeSequence("\x1b[57420u"), "\x1b[B"); // down (kitty PUA)
});

test("normalizeEscapeSequence decodes kitty printable CSI-u text", () => {
  assert.equal(normalizeEscapeSequence("\x1b[97u"), "a");
  assert.equal(normalizeEscapeSequence("\x1b[97;2u"), "A"); // shift+letter
  assert.equal(normalizeEscapeSequence("\x1b[32u"), " ");
});

test("normalizeEscapeSequence passes legacy modal tokens through", () => {
  assert.equal(normalizeEscapeSequence("\x1b[Z"), "\x1b[Z");
  assert.equal(normalizeEscapeSequence("\x1b[A"), "\x1b[A");
  assert.equal(normalizeEscapeSequence("\x1b[B"), "\x1b[B");
  assert.equal(normalizeEscapeSequence("\x1b[C"), "\x1b[C");
  assert.equal(normalizeEscapeSequence("\x1b[D"), "\x1b[D");
});

test("normalizeEscapeSequence ignores release, modifier-only and unknown sequences", () => {
  assert.equal(normalizeEscapeSequence("\x1b[13;1:3u"), undefined); // release
  assert.equal(normalizeEscapeSequence("\x1b[1;2A"), undefined); // shift+up: no modal action
  assert.equal(normalizeEscapeSequence("\x1b[99;5u"), undefined); // ctrl+c: no modal action
  assert.equal(normalizeEscapeSequence("\x1b[1;3P"), undefined); // unknown function key
});
