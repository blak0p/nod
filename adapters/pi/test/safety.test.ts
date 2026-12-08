// Safety screening ported from the Claude Code mod (adapters/claude-code/nod/
// hooks/register.js, T6 R1-001): commands that could render differently in
// the approval UI than they run, or that carry invisible/bidi/format Unicode,
// are rejected BEFORE asking. Same rules, same messages (pi-rpc-mode S5).

import { test } from "node:test";
import assert from "node:assert/strict";
import {
  endMarkerText,
  findUnsafeCommandChar,
  findUnsafeCommandLayout,
  hasSudoToken,
  END_MARKER_PREFIX,
} from "../src/safety.ts";

test("findUnsafeCommandChar: a clean command is accepted", () => {
  assert.equal(findUnsafeCommandChar("echo hi && ls -la /tmp"), null);
  assert.equal(findUnsafeCommandChar("printf 'a\\tb\\nc'"), null);
  // \n and \t stay allowed; visible exotic spaces stay allowed.
  assert.equal(findUnsafeCommandChar("echo a\necho\tb"), null);
  assert.equal(findUnsafeCommandChar("echo\u00A0\u2003\u202F\u3000hi"), null);
});

test("findUnsafeCommandChar: terminal control characters are refused with the exact class", () => {
  assert.match(
    findUnsafeCommandChar("echo\x1b hi") ?? "",
    /ESC \(U\+001B\).*terminal control characters are not allowed/,
  );
  assert.match(
    findUnsafeCommandChar("echo\r hi") ?? "",
    /carriage return \(CR\) \(U\+000D\)/,
  );
  assert.match(
    findUnsafeCommandChar("echo\u0000 hi") ?? "",
    /NUL \(U\+0000\)/,
  );
  assert.match(
    findUnsafeCommandChar("echo\u007f hi") ?? "",
    /DELETE \(DEL\) \(U\+007F\)/,
  );
  assert.match(findUnsafeCommandChar("echo\u0007 hi") ?? "", /C0 control character \(U\+0007\)/);
  assert.match(findUnsafeCommandChar("echo\u009b hi") ?? "", /C1 control character \(U\+009B\)/);
});

test("findUnsafeCommandChar: invisible/bidi/format Unicode is refused", () => {
  // Cf: zero-width space, bidi override, Arabic letter mark, Mongolian vowel separator.
  for (const cp of ["\u200B", "\u202E", "\u061C", "\u180E", "\u2066", "\uFEFF"]) {
    assert.match(
      findUnsafeCommandChar(`echo${cp} hi`) ?? "",
      /invisible\/format character \(Unicode Cf\)/,
      `expected Cf refusal for U+${cp.codePointAt(0)?.toString(16)}`,
    );
  }
  // Variation selector and invisible filler (not Cf).
  assert.match(
    findUnsafeCommandChar("echo\uFE0F hi") ?? "",
    /invisible filler or variation selector \(U\+FE0F\)/,
  );
  assert.match(
    findUnsafeCommandChar("echo\u3164 hi") ?? "",
    /invisible filler or variation selector \(U\+3164\)/,
  );
  // Private use and line separator classes.
  assert.match(findUnsafeCommandChar("echo\uE000 hi") ?? "", /private-use character/);
  assert.match(findUnsafeCommandChar("echo\u2028 hi") ?? "", /line\/paragraph separator/);
  // The message never contains the command text.
  const msg = findUnsafeCommandChar("echo SECRET_VALUE\u200B") ?? "";
  assert.ok(!msg.includes("SECRET_VALUE"));
});

test("findUnsafeCommandLayout: end-marker-shaped text is refused", () => {
  assert.equal(END_MARKER_PREFIX, "(--- end of command,");
  assert.match(
    findUnsafeCommandLayout(`echo hi ${END_MARKER_PREFIX} 99 chars ---)`) ?? "",
    /end-of-command marker text/,
  );
});

test("findUnsafeCommandLayout: padding runs and huge whitespace lines are refused", () => {
  // More than 3 consecutive lines without an alphanumeric character (blank,
  // punctuation-only: a line like "# one" holds letters and is NOT padding).
  const padded = "echo hi\n#\n#\n#\n#\n";
  assert.match(findUnsafeCommandLayout(padded) ?? "", /blank or comment-only lines/);
  // Up to 3 are fine (occasional comment lines in a normal script).
  assert.equal(findUnsafeCommandLayout("echo hi\n#\n#\n#"), null);
  assert.equal(findUnsafeCommandLayout("echo hi\n# one\n# two\n"), null);
  // A single line of more than 200 whitespace characters.
  assert.match(
    findUnsafeCommandLayout(`echo hi\n${" ".repeat(201)}\necho bye`) ?? "",
    /single line of more than 200 whitespace characters/,
  );
  assert.equal(findUnsafeCommandLayout(`echo hi\n${" ".repeat(200)}\necho bye`), null);
});

test("endMarkerText: counts the command characters", () => {
  assert.equal(endMarkerText("abc"), "(--- end of command, 3 chars ---)");
});

test("hasSudoToken: word-boundary sudo detection (warning only)", () => {
  assert.equal(hasSudoToken("sudo whoami"), true);
  assert.equal(hasSudoToken("sudo"), true);
  assert.equal(hasSudoToken("apt && sudo apt update"), true);
  assert.equal(hasSudoToken("pseudo sudoer"), false);
  assert.equal(hasSudoToken("echo sudo_less"), false);
});