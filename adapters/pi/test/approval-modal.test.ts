import { test } from "node:test";
import assert from "node:assert/strict";
import { ApprovalModal } from "../src/approval-modal.ts";
import type { ApprovalResult, ModalTheme } from "../src/approval-modal.ts";

// Fake theme that ADDS width (tags/asterisks), so the width tests prove the
// module measures plain text, not styled output.
const theme: ModalTheme = {
  fg: (c, t) => `<${c}>${t}</${c}>`,
  bold: (t) => `*${t}*`,
};

function strip(s: string): string {
  return s.replace(/<[^>]*>|\*/g, "");
}

// Local helpers injected into the module (index.ts injects the pi-tui ones).
function visibleWidth(s: string): number {
  return [...s].length;
}

function truncate(s: string, width: number): string {
  return [...s].slice(0, Math.max(0, width)).join("");
}

function wrap(text: string, width: number): string[] {
  if (width <= 0) return [text];
  const out: string[] = [];
  let line = "";
  for (const word of text.split(/\s+/).filter(Boolean)) {
    const candidate = line ? `${line} ${word}` : word;
    if (candidate.length <= width) {
      line = candidate;
    } else if (word.length > width) {
      if (line) {
        out.push(line);
        line = "";
      }
      let rest = word;
      while (rest.length > width) {
        out.push(rest.slice(0, width));
        rest = rest.slice(width);
      }
      line = rest;
    } else {
      if (line) {
        out.push(line);
      }
      out.push(word);
      line = "";
    }
  }
  if (line) out.push(line);
  return out.length > 0 ? out : [""];
}

interface ModalOverrides {
  command?: string;
  cwd?: string;
  secretNames?: string[];
  sudo?: boolean;
}

function makeModal(over: ModalOverrides = {}) {
  const results: ApprovalResult[] = [];
  const modal = new ApprovalModal({
    command: over.command ?? "echo hi",
    cwd: over.cwd ?? "/tmp/proj",
    secretNames: over.secretNames ?? [],
    sudo: over.sudo ?? false,
    theme,
    wrap,
    visibleWidth,
    truncate,
    onResolve: (r) => results.push(r),
  });
  return { modal, results };
}

// The single line carrying the focus marker `›`, checked by label.
function focusedLines(lines: string[]): string[] {
  return lines.map(strip).filter((l) => l.includes("›"));
}

function assertFocusOn(lines: string[], label: string): void {
  const focused = focusedLines(lines);
  assert.equal(focused.length, 1, `exactly one focused line, got: ${JSON.stringify(focused)}`);
  assert.ok(focused[0].includes(label), `focus on ${label}, got: ${focused[0]}`);
}

test("every rendered line fits the given width, even with a width-adding theme", () => {
  const { modal } = makeModal({
    command: "curl -H \"Authorization: Bearer $API_TOKEN\" https://example.com/" + "z".repeat(120),
    secretNames: ["API_TOKEN"],
    sudo: true,
  });
  for (const width of [80, 60, 40, 20, 10]) {
    const lines = modal.render(width);
    assert.ok(lines.length > 0);
    for (const line of lines) {
      const plain = strip(line);
      assert.ok(
        plain.length <= width,
        `line exceeds width ${width}: (${plain.length}) ${JSON.stringify(plain)}`,
      );
    }
  }
});

test("the full command is wrapped and never truncated", () => {
  const longToken = "z".repeat(120);
  const command = `curl https://example.com/${longToken} --secret $API_TOKEN trailing-word-9999`;
  const { modal } = makeModal({ command, secretNames: ["API_TOKEN"] });
  const rendered = modal.render(60).map(strip).join("\n");
  // Head and tail of the command survive: nothing was cut off.
  assert.ok(rendered.includes("curl"), "command head missing");
  assert.ok(rendered.includes("trailing-word-9999"), "command tail missing (truncated?)");
  assert.ok(rendered.includes("--secret"), "middle of command missing");
  // The long token is split across lines, but no character is dropped.
  const zCount = (rendered.match(/z/g) ?? []).length;
  assert.ok(zCount >= 120, `expected >=120 z characters, got ${zCount}`);
  // No single line carries the whole token.
  assert.ok(!modal.render(60).some((l) => strip(l).includes(longToken)));
});

test("typed secret values never appear in any rendered line, only bullets", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN"], sudo: true });
  modal.handleInput("s3cr3t");
  modal.handleInput("\t");
  modal.handleInput("sudo-pw-42");
  const rendered = modal.render(60).join("\n");
  assert.ok(!rendered.includes("s3cr3t"), "secret value leaked into rendering");
  assert.ok(!rendered.includes("sudo-pw-42"), "sudo password leaked into rendering");
  assert.ok(rendered.includes("••••••"), "six bullets for s3cr3t");
  assert.ok(rendered.includes("••••••••••"), "eleven bullets for sudo-pw-42");
});

test("backspace deletes a character before render", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("abcd");
  modal.handleInput("\x7f");
  const rendered = modal.render(60).map(strip).join("\n");
  assert.ok(rendered.includes("•••"));
  assert.ok(!rendered.includes("••••"));
});

test("Tab and Down move focus forward, Up and Shift+Tab move it back", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN", "OTHER"], sudo: true });
  assertFocusOn(modal.render(60), "API_TOKEN");
  modal.handleInput("\t");
  assertFocusOn(modal.render(60), "OTHER");
  modal.handleInput("\t");
  assertFocusOn(modal.render(60), "sudo password");
  modal.handleInput("\x1b[B"); // down: wraps to first
  assertFocusOn(modal.render(60), "API_TOKEN");
  modal.handleInput("\x1b[A"); // up: wraps to last
  assertFocusOn(modal.render(60), "sudo password");
  modal.handleInput("\x1b[Z"); // shift+tab back
  assertFocusOn(modal.render(60), "OTHER");
});

test("typing goes only to the focused field", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN", "OTHER"] });
  modal.handleInput("\t"); // focus OTHER
  modal.handleInput("xyz");
  const rendered = modal.render(60).map(strip).join("\n");
  // Field lines carry the label but not the "secrets:" summary line.
  const fieldLine = (label: string): string =>
    rendered.split("\n").find((l) => l.includes(label) && !l.includes("secrets:")) ?? "";
  assert.ok(!fieldLine("API_TOKEN").includes("•"), "unfocused field must show no bullets");
  assert.ok(fieldLine("OTHER").includes("•••"), "focused field shows the typed bullets");
  assert.ok(fieldLine("OTHER").includes("›"), "focus marker on OTHER");
});

test("Enter with an empty field does not submit and moves focus to the first empty one", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN", "OTHER"] });
  // T11: Enter only acts after a bounded render (the guard returns before
  // the focus-move logic, like in the too-small box).
  modal.render(60, 20);
  modal.handleInput("aaa"); // API_TOKEN filled, focus still on it
  modal.handleInput("\t");
  modal.handleInput("\r"); // OTHER empty: no submit
  assert.deepEqual(results, []);
  assertFocusOn(modal.render(60, 20), "OTHER");
  modal.handleInput("\t"); // back to API_TOKEN (filled)
  modal.handleInput("\r"); // OTHER still empty: no submit, focus jumps to it
  assert.deepEqual(results, []);
  assertFocusOn(modal.render(60, 20), "OTHER");
});

test("Enter with all fields filled resolves approved with the values", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN", "OTHER"] });
  // T11: approval now requires a bounded render showing the command.
  modal.render(60, 20);
  modal.handleInput("aaa");
  modal.handleInput("\t");
  modal.handleInput("bbb");
  modal.handleInput("\r");
  assert.deepEqual(results, [{ approved: true, values: { API_TOKEN: "aaa", OTHER: "bbb" } }]);
});

test("Enter with all fields filled includes the sudo password separately", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"], sudo: true });
  // T11: approval now requires a bounded render showing the command.
  modal.render(60, 20);
  modal.handleInput("aaa");
  modal.handleInput("\t");
  const typedSudo = "pw12"; // fake test input, not a credential
  modal.handleInput(typedSudo);
  modal.handleInput("\r");
  assert.deepEqual(results, [
    { approved: true, values: { API_TOKEN: "aaa" }, sudoPassword: typedSudo },
  ]);
});

test("Esc resolves denied", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"], sudo: true });
  modal.handleInput("partial");
  modal.handleInput("\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

test("after resolving, further input and deny() are ignored", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  // T11: approval now requires a bounded render showing the command.
  modal.render(60, 20);
  // Resolved by Enter (inside the chunk) BEFORE the later input and deny().
  modal.handleInput("aaa\r");
  modal.deny();
  modal.handleInput("\x1b");
  modal.handleInput("bbb\r");
  assert.equal(results.length, 1);
  assert.deepEqual(results[0], { approved: true, values: { API_TOKEN: "aaa" } });
});

test("no-field mode shows Run and Deny buttons; Left/Right move, Enter chooses", () => {
  const { modal, results } = makeModal({ command: "echo hi" });
  // T11: bounded render — Enter on Deny only resolves after one.
  const initial = modal.render(60, 20).join("\n");
  assert.ok(strip(initial).includes("[ Run ]"));
  assert.ok(strip(initial).includes("[ Deny ]"));
  // Run starts focused (accent+bold), Deny muted.
  assert.ok(initial.includes("<accent>*[ Run ]*</accent>"), "Run focused initially");
  assert.ok(initial.includes("<muted>[ Deny ]</muted>"), "Deny muted initially");
  modal.handleInput("\x1b[C"); // right -> Deny
  const moved = modal.render(60, 20).join("\n");
  assert.ok(moved.includes("<accent>*[ Deny ]*</accent>"), "Deny focused after right");
  assert.ok(moved.includes("<muted>[ Run ]</muted>"), "Run muted after right");
  modal.handleInput("\r");
  assert.deepEqual(results, [{ approved: false }]);
});

test("no-field mode: Tab moves and Enter on Run approves with empty values", () => {
  const { modal, results } = makeModal({ command: "echo hi" });
  // T11: approval now requires a bounded render showing the command.
  modal.render(60, 20);
  modal.handleInput("\t"); // -> Deny
  modal.handleInput("\x1b[D"); // left -> Run
  modal.handleInput("\r");
  assert.deepEqual(results, [{ approved: true, values: {} }]);
});

test("Esc in no-field mode also denies", () => {
  const { modal, results } = makeModal({ command: "echo hi" });
  modal.handleInput("\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

test("sudo shows the runs-as-root warning line", () => {
  const withSudo = makeModal({ sudo: true });
  const rendered = withSudo.modal.render(60).join("\n");
  assert.ok(strip(rendered).includes("runs as root"), "warning line missing");
  assert.ok(rendered.includes("<warning>"), "warning not colored via theme");
  const withoutSudo = makeModal({ sudo: false });
  assert.ok(!strip(withoutSudo.modal.render(60).join("\n")).includes("runs as root"));
});

test("shows cwd, secret names and the exact command", () => {
  const { modal } = makeModal({
    command: "deploy --env production",
    cwd: "/home/user/project",
    secretNames: ["API_TOKEN", "DB_URL"],
    sudo: false,
  });
  const rendered = strip(modal.render(80).join("\n"));
  assert.ok(rendered.includes("deploy --env production"));
  assert.ok(rendered.includes("/home/user/project"));
  assert.ok(rendered.includes("API_TOKEN"));
  assert.ok(rendered.includes("DB_URL"));
  assert.ok(rendered.includes("nod · approve command"), "title in the top border");
  assert.ok(rendered.includes("esc"), "esc hint");
  assert.ok(rendered.includes("tab next • enter run • esc deny"), "footer hint");
});

test("R3: a chunked key sequence \"token\\r\" fills the field and submits", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  // T11: approval now requires a bounded render showing the command.
  modal.render(60, 20);
  modal.handleInput("token\r");
  assert.deepEqual(results, [{ approved: true, values: { API_TOKEN: "token" } }]);
});

test("R3: a chunked \"abc\\x1b\" denies at the Esc position", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("abc\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

test("R3: a chunked \"ab\\t\" moves focus and the first field still edits on refocus", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN", "OTHER"] });
  modal.handleInput("ab\t"); // a,b into API_TOKEN, then Tab moves to OTHER
  // T11: bounded renders — the final Enter below may only approve after one.
  assertFocusOn(modal.render(60, 20), "OTHER");
  modal.handleInput("\x1b[Z"); // shift+tab back to API_TOKEN
  assertFocusOn(modal.render(60, 20), "API_TOKEN");
  modal.handleInput("c"); // first field still editable after the chunk
  modal.handleInput("\t"); // -> OTHER
  modal.handleInput("d\r"); // d into OTHER, Enter: both filled -> approve
  assert.deepEqual(results, [
    { approved: true, values: { API_TOKEN: "abc", OTHER: "d" } },
  ]);
});

test("R3: newlines inside a bracketed paste are dropped, not treated as Enter", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("\x1b[200~ab\ncd\x1b[201~");
  assert.deepEqual(results, []); // not submitted
  const rendered = modal.render(60).join("\n");
  assert.ok(rendered.includes("••••"), "four bullets for ab+cd");
  assert.ok(!rendered.includes("•••••"), "no bullet for the dropped newline");
});

test("R1-001: control characters in the command render escaped, never raw", () => {
  const { modal } = makeModal({ command: "echo \x1b[8m hi\r\nworld" });
  const lines = modal.render(60);
  assert.ok(lines.length > 0);
  for (const line of lines) {
    const plain = strip(line);
    assert.ok(
      !/[\x00-\x1f\x7f-\x9f]/.test(plain),
      `raw control byte in line: ${JSON.stringify(plain)}`,
    );
  }
  const rendered = strip(lines.join("\n"));
  assert.ok(rendered.includes("\\x1b[8m"), "escaped ESC form missing");
  assert.ok(rendered.includes("\\r"), "escaped CR form missing");
  // T9: \n is no longer the literal "\n" escape — it becomes a real row
  // break marked with ↵ (the \r before it stays escaped).
  assert.ok(rendered.includes("↵"), "line-break marker missing");
  const rows = lines.map(strip);
  assert.ok(rows.some((l) => l.includes("echo") && !l.includes("world")), "first logical line lost");
  assert.ok(rows.some((l) => l.includes("world") && !l.includes("echo")), "second logical line lost");
});

test("R1-001: tabs and C1 control characters in commands and secret names render escaped", () => {
  const { modal } = makeModal({
    command: "echo one\techo \u0085 two",
    secretNames: ["BAD\u0007NAME", "OK_NAME"],
  });
  const rendered = strip(modal.render(80).join("\n"));
  assert.ok(rendered.includes("\\t"), "escaped tab form missing");
  assert.ok(rendered.includes("\\x85"), "escaped C1 form missing");
  assert.ok(rendered.includes("BAD\\x07NAME"), "escaped control in secret name missing");
  assert.ok(rendered.includes("OK_NAME"), "clean secret name unchanged");
  for (const line of strip(modal.render(80).join("\n")).split("\n")) {
    assert.ok(!/[\x00-\x1f\x7f-\x9f]/.test(line), `raw control byte: ${JSON.stringify(line)}`);
  }
});

test("bracketed paste into the focused field inserts bullets without leaks", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("\x1b[200~past\x1b[201~");
  const rendered = modal.render(60).join("\n");
  assert.ok(!rendered.includes("past"));
  assert.ok(rendered.includes("••••"));
});
// ---------------------------------------------------------------------------
// T8: overlay height scrolling (R3-overlay-height-clipping)
// ---------------------------------------------------------------------------

// A command long enough to overflow any small maxRows: head and tail markers
// on distinct wrapped lines.
const SCROLL_COMMAND =
  "HEAD curl -H \"Authorization: Bearer $API_TOKEN\" " + "z".repeat(240) + " TAIL";

test("T8: render never returns more lines than maxRows", () => {
  const { modal } = makeModal({ command: SCROLL_COMMAND, secretNames: ["API_TOKEN"] });
  for (const maxRows of [1, 2, 3, 4, 5, 6, 7, 8, 10, 12, 20, 40]) {
    const lines = modal.render(60, maxRows);
    assert.ok(
      lines.length <= maxRows,
      `render(60, ${maxRows}) returned ${lines.length} lines`,
    );
  }
});

test("T8: when clipped, title, focused field and footer stay visible", () => {
  const { modal } = makeModal({ command: SCROLL_COMMAND, secretNames: ["API_TOKEN"] });
  const lines = modal.render(60, 10).map(strip);
  assert.ok(lines[0].includes("nod · approve command"), "title line missing at top");
  assert.ok(lines.some((l) => l.includes("›")), "focused field line missing");
  assert.ok(lines.some((l) => l.includes("tab next • enter run")), "footer missing");
  assert.ok(lines[lines.length - 1].includes("╰"), "bottom border is the last line");
});

test("T8: a muted scroll indicator appears when the command overflows", () => {
  const { modal } = makeModal({ command: SCROLL_COMMAND, secretNames: ["API_TOKEN"] });
  const initial = strip(modal.render(60, 10).join("\n"));
  assert.match(initial, /↓ \d+ more/, "missing 'N more lines below' indicator");
  assert.ok(!initial.includes("↑"), "no 'above' indicator before scrolling");
  modal.handleInput("\x1b[6~"); // PageDown
  const scrolled = strip(modal.render(60, 10).join("\n"));
  assert.match(scrolled, /↑ \d+/, "missing 'N lines above' indicator after PageDown");
});

test("T8: PageDown reveals later command lines and the full command is reachable", () => {
  const { modal } = makeModal({ command: SCROLL_COMMAND, secretNames: ["API_TOKEN"] });
  const head = strip(modal.render(60, 10).join("\n"));
  assert.ok(head.includes("HEAD"), "command head visible initially");
  assert.ok(!head.includes("TAIL"), "command tail must be hidden initially");
  let reachedTail = false;
  for (let i = 0; i < 12; i++) {
    modal.handleInput("\x1b[6~"); // PageDown
    const lines = modal.render(60, 10);
    assert.ok(lines.length <= 10, `PageDown broke the maxRows bound at step ${i}`);
    const text = strip(lines.join("\n"));
    assert.ok(text.includes("›"), "focused field must stay visible while scrolling");
    if (text.includes("TAIL")) {
      reachedTail = true;
      break;
    }
  }
  assert.ok(reachedTail, "the full command must be reachable by scrolling (TAIL never seen)");
});

test("T8: the pgup/pgdn footer hint appears only when scrolling is possible", () => {
  const { modal } = makeModal({ command: SCROLL_COMMAND, secretNames: ["API_TOKEN"] });
  assert.ok(!strip(modal.render(60).join("\n")).includes("pgup"), "hint without maxRows");
  assert.ok(!strip(modal.render(60, 100).join("\n")).includes("pgup"), "hint when content fits");
  assert.ok(
    strip(modal.render(60, 10).join("\n")).includes("pgup/pgdn scroll"),
    "hint missing when the command overflows",
  );
});

test("T8: buttons mode scrolls the command with Up/Down when it overflows", () => {
  const { modal, results } = makeModal({ command: SCROLL_COMMAND });
  const initial = strip(modal.render(60, 8).join("\n"));
  assert.ok(initial.includes("HEAD"), "head visible initially");
  assert.ok(!initial.includes("TAIL"), "tail hidden initially");
  let reachedTail = false;
  for (let i = 0; i < 12; i++) {
    modal.handleInput("\x1b[B"); // down: scroll, not button focus
    const lines = modal.render(60, 8);
    assert.ok(lines.length <= 8, "maxRows bound broken while scrolling");
    const text = strip(lines.join("\n"));
    assert.ok(text.includes("[ Run ]") && text.includes("[ Deny ]"), "buttons stay visible");
    if (text.includes("TAIL")) {
      reachedTail = true;
      break;
    }
  }
  assert.ok(reachedTail, "tail reachable with Down in buttons mode");
  // Up scrolls back to the head.
  for (let i = 0; i < 12; i++) modal.handleInput("\x1b[A");
  assert.ok(strip(modal.render(60, 8).join("\n")).includes("HEAD"), "head reachable with Up");
  // Enter still chooses after scrolling.
  modal.handleInput("\r");
  assert.deepEqual(results, [{ approved: true, values: {} }]);
});

test("T8: fields mode keeps Up/Down on focus when the command overflows", () => {
  const { modal } = makeModal({
    command: SCROLL_COMMAND,
    secretNames: ["API_TOKEN", "OTHER"],
  });
  assertFocusOn(modal.render(60, 10), "API_TOKEN");
  modal.handleInput("\x1b[B"); // down moves focus, does not scroll
  assertFocusOn(modal.render(60, 10), "OTHER");
  modal.handleInput("\x1b[A"); // up moves focus back
  assertFocusOn(modal.render(60, 10), "API_TOKEN");
});

test("T8: minimal sizes degrade sanely — never throw, never exceed maxRows", () => {
  const { modal } = makeModal({ command: SCROLL_COMMAND, secretNames: ["API_TOKEN"] });
  for (let maxRows = 1; maxRows <= 8; maxRows++) {
    const lines = modal.render(60, maxRows);
    assert.ok(lines.length > 0, `no lines rendered for maxRows=${maxRows}`);
    assert.ok(lines.length <= maxRows, `maxRows=${maxRows} exceeded: ${lines.length}`);
  }
});

test("T8: a minimal maxRows still shows title, one command line, the field and the footer", () => {
  // R1-001 budget: 5 fixed rows + the field + 2 viewport rows = 8 is the minimum full layout.
  const { modal } = makeModal({ command: "alpha " + "beta ".repeat(60), secretNames: ["API_TOKEN"] });
  const lines = modal.render(60, 8).map(strip);
  assert.equal(lines.length, 8);
  assert.ok(lines[0].includes("nod · approve command"), "title missing");
  assert.ok(lines.some((l) => l.includes("alpha")), "one command line missing");
  assert.ok(lines.some((l) => l.includes("›")), "focused field missing");
  assert.ok(lines.some((l) => l.includes("tab next • enter run")), "footer missing");
});

// Review fix R1-001 (lineage review-2607cbea528e4a81): height budget.
test("R1-001: 20 secrets on maxRows 19 collapse to the focused field plus a counter", () => {
  const names = Array.from({ length: 20 }, (_, i) => `SECRET_${i}`);
  const { modal } = makeModal({ command: "deploy --all $SECRET_0 $SECRET_1", secretNames: names });
  for (let maxRows = 1; maxRows <= 19; maxRows++) {
    assert.ok(modal.render(60, maxRows).length <= maxRows, `maxRows=${maxRows} exceeded`);
  }
  const lines = modal.render(60, 19).map(strip);
  assert.ok(lines.some((l) => l.includes("deploy")), "command row missing");
  assert.ok(lines.some((l) => l.includes("field 1 of 20")), "collapsed counter missing");
  assert.ok(lines.some((l) => l.includes("tab next • enter run")), "footer missing");
  assert.equal(lines.filter((l) => l.includes("›")).length, 1, "exactly one focused field row");
  // Tab moves to field 2: the shown field follows focus, counter updates.
  modal.handleInput("\t");
  const after = modal.render(60, 19).map(strip);
  const focused = after.filter((l) => l.includes("›"));
  assert.equal(focused.length, 1);
  assert.ok(focused[0].includes("SECRET_1"), `focus on field 2, got: ${focused[0]}`);
  assert.ok(after.some((l) => l.includes("field 2 of 20")), "counter did not follow focus");
});

test("R1-001: a too-small maxRows shows a too-small message and Enter never approves", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  const lines = modal.render(60, 5);
  assert.ok(lines.length > 0 && lines.length <= 5, `bad render: ${lines.length} lines`);
  const text = strip(lines.join("\n"));
  assert.ok(text.includes("too small"), "too-small message missing");
  assert.ok(!text.includes("echo hi"), "command must not be shown in the too-small box");
  modal.handleInput("aaa"); // fill the field anyway
  modal.handleInput("\r"); // Enter must NOT approve
  assert.deepEqual(results, []);
  modal.handleInput("\x1b"); // esc still denies
  assert.deepEqual(results, [{ approved: false }]);
});

test("R1-001: a too-small box blocks Enter in buttons mode too", () => {
  const { modal, results } = makeModal({ command: "echo hi" });
  modal.render(60, 5);
  modal.handleInput("\r"); // Run focused: must not approve
  assert.deepEqual(results, []);
  modal.handleInput("\x1b[C"); // right -> Deny
  modal.handleInput("\r"); // Enter on Deny: only esc/deny resolves
  assert.deepEqual(results, []);
  modal.handleInput("\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

// ---------------------------------------------------------------------------
// T8: kitty keyboard protocol keys (fake kitty sequences, pure module)
// ---------------------------------------------------------------------------

test("T8: kitty enter \\x1b[13u submits like Enter", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  // T11: approval now requires a bounded render showing the command.
  modal.render(60, 20);
  modal.handleInput("tok\x1b[13u");
  assert.deepEqual(results, [{ approved: true, values: { API_TOKEN: "tok" } }]);
});

test("T8: kitty escape \\x1b[27u denies like Esc", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("tok\x1b[27u");
  assert.deepEqual(results, [{ approved: false }]);
});

test("T8: kitty tab \\x1b[9u and shift+tab \\x1b[9;2u move focus", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN", "OTHER"] });
  modal.handleInput("\x1b[9u");
  assertFocusOn(modal.render(60), "OTHER");
  modal.handleInput("\x1b[9;2u");
  assertFocusOn(modal.render(60), "API_TOKEN");
});

test("T8: kitty backspace \\x1b[127u deletes a character", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("abcd\x1b[127u");
  const rendered = strip(modal.render(60).join("\n"));
  assert.ok(rendered.includes("•••"), "three bullets after backspace");
  assert.ok(!rendered.includes("••••"), "four bullets leaked");
});

test("T8: a kitty release event \\x1b[13;1:3u is ignored", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN", "OTHER"] });
  modal.handleInput("tok\x1b[13;1:3u"); // release of enter: no submit, no focus move
  assert.deepEqual(results, []);
  assertFocusOn(modal.render(60), "API_TOKEN");
  modal.handleInput("\x1b[9u"); // a real press still works afterwards
  assertFocusOn(modal.render(60), "OTHER");
});

test("T8: kitty printable CSI-u text types into the focused field", () => {
  const { modal } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("x\x1b[97uy");
  const rendered = strip(modal.render(60).join("\n"));
  assert.ok(rendered.includes("•••"), "three bullets for x+a+y");
});

test("T8: chunked input mixing legacy and kitty sequences still works", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN", "OTHER"] });
  // T11: approval now requires a bounded render showing the command.
  modal.render(60, 20);
  modal.handleInput("ab\x1b[9ucd\r"); // ab into field 1, kitty tab, cd into field 2, Enter
  assert.deepEqual(results, [{ approved: true, values: { API_TOKEN: "ab", OTHER: "cd" } }]);
});

// ---------------------------------------------------------------------------
// T9: each command line on its own row (\n -> real break + muted ↵)
// ---------------------------------------------------------------------------

test("T9: each \\n of the command starts a new row and the break shows ↵", () => {
  const { modal } = makeModal({ command: "echo one\necho two" });
  const raw = modal.render(60);
  const lines = raw.map(strip);
  assert.ok(
    !lines.some((l) => l.includes("echo one") && l.includes("echo two")),
    "both lines glued into one row",
  );
  const first = lines.find((l) => l.includes("echo one")) ?? "";
  const second = lines.find((l) => l.includes("echo two")) ?? "";
  assert.ok(first.includes("↵"), "break marker missing at the end of the first line");
  assert.ok(!second.includes("↵"), "last line must not carry a break marker");
  // The ↵ mark is styled muted through the theme.
  assert.ok(raw.join("\n").includes("<muted>↵</muted>"), "↵ not colored via theme");
});

test("T9: trailing newline and blank lines stay visible", () => {
  const { modal } = makeModal({ command: "a\n\nb\n" });
  const lines = modal.render(60).map(strip);
  const aLine = lines.findIndex((l) => l.includes("a") && l.includes("↵"));
  assert.ok(aLine !== -1, "first line with break marker missing");
  // The empty second row keeps its own row: a lone ↵ row between "a ↵" and "b ↵".
  const lone = lines.filter((l) => /^[│\s]*↵[│\s]*$/.test(l));
  assert.ok(lone.length >= 1, "blank line with ↵ marker missing");
  const bLine = lines.findIndex((l) => l.includes("b") && l.includes("↵"));
  assert.ok(bLine > aLine, "'b ↵' must follow the blank row");
  // The trailing \n leaves one empty row after "b ↵".
  const after = lines.slice(bLine + 1);
  assert.ok(
    after.some((l) => /^[│\s]*$/.test(l)),
    "trailing newline did not leave an empty row",
  );
});

test("T9: a \\r\\n sequence shows as escaped \\r + ↵ + break, never a raw CR", () => {
  const { modal } = makeModal({ command: "first\r\nsecond" });
  const raw = modal.render(60);
  const lines = raw.map(strip);
  const first = lines.find((l) => l.includes("first")) ?? "";
  assert.ok(first.includes("\\r"), "escaped \\r form missing");
  assert.ok(first.includes("↵"), "break marker missing after the \\r");
  assert.ok(!first.includes("second"), "second logical line must be on its own row");
  assert.ok(lines.some((l) => l.includes("second") && !l.includes("↵")));
  for (const line of raw) {
    assert.ok(
      !/[\x00-\x1f\x7f-\x9f]/.test(strip(line)),
      `raw control byte in line: ${JSON.stringify(strip(line))}`,
    );
  }
});

test("T9: wrapped continuation rows keep the two-space indent", () => {
  const { modal } = makeModal({ command: "word ".repeat(40).trim() });
  const lines = modal.render(40).map(strip);
  const wrapped = lines.filter((l) => l.includes("word"));
  assert.ok(wrapped.length >= 2, "long line did not wrap");
  for (const line of wrapped) {
    assert.ok(line.startsWith("│  "), `continuation row not indented: ${JSON.stringify(line)}`);
  }
});

test("T9: secret names stay fully escaped — a \\n inside never breaks a row", () => {
  const { modal } = makeModal({ secretNames: ["BAD\nNAME"] });
  const raw = modal.render(80);
  const rendered = strip(raw.join("\n"));
  assert.ok(rendered.includes("BAD\\nNAME"), "escaped newline in secret name missing");
  for (const line of raw) {
    assert.ok(
      !/[\x00-\x1f\x7f-\x9f]/.test(strip(line)),
      `raw control byte in line: ${JSON.stringify(strip(line))}`,
    );
  }
});

test("T9: scrolling reaches the last row of a 60-line command", () => {
  const command = Array.from({ length: 60 }, (_, i) => `line-${String(i).padStart(2, "0")}`)
    .join("\n");
  const { modal } = makeModal({ command, secretNames: ["API_TOKEN"] });
  const initial = strip(modal.render(60, 12).join("\n"));
  assert.ok(initial.includes("line-00"), "first row visible initially");
  assert.ok(!initial.includes("line-59"), "last row hidden initially");
  let reached = false;
  for (let i = 0; i < 25; i++) {
    modal.handleInput("\x1b[6~"); // PageDown
    const lines = modal.render(60, 12);
    assert.ok(lines.length <= 12, `maxRows bound broken at step ${i}`);
    const text = strip(lines.join("\n"));
    assert.ok(text.includes("›"), "focused field must stay visible while scrolling");
    if (text.includes("line-59")) {
      reached = true;
      break;
    }
  }
  assert.ok(reached, "the last command row must be reachable by scrolling");
});

// ---------------------------------------------------------------------------
// T10: single source of truth for the approval-blocked height budget (S3, S14)
// Review finding R3-blocked-formula-duplicated: render()'s too-small decision
// and the approvalBlocked guard must never drift apart. Pinned through the
// public interface: "command shown in the rendered output" ⇔ "Enter approves",
// at the exact threshold row and ±1, for every field count (0 = buttons mode).
// ---------------------------------------------------------------------------

interface BudgetCase {
  secretNames: string[];
  /** Smallest maxRows where the command is shown AND Enter approves. */
  threshold: number;
}

const BUDGET_CASES: BudgetCase[] = [
  { secretNames: [], threshold: 8 }, // buttons mode: 5 fixed + 1 button row + 2 viewport
  { secretNames: ["API_TOKEN"], threshold: 8 }, // one field: same budget
  { secretNames: ["API_TOKEN", "OTHER"], threshold: 9 }, // two fields: 5 + 2 (focused + counter) + 2
  // Three fields: collapsed layout (focused + counter) already shows the
  // command at 9; the full field list only fits at 10. Both must approve.
  { secretNames: ["A_TOKEN", "B_TOKEN", "C_TOKEN"], threshold: 9 },
];

test("T10: command shown ⇔ Enter approves at threshold and ±1 for every field count", () => {
  for (const { secretNames, threshold } of BUDGET_CASES) {
    for (const maxRows of [threshold - 1, threshold, threshold + 1]) {
      const label = `${secretNames.length} fields, maxRows=${maxRows} (threshold ${threshold})`;
      const { modal, results } = makeModal({
        command: "MARKER_CMD deploy --env production",
        secretNames,
      });
      const rendered = strip(modal.render(60, maxRows).join("\n"));
      const commandShown = rendered.includes("MARKER_CMD");
      // Fill every field (buttons mode: nothing to type), then press Enter.
      for (const _name of secretNames) {
        modal.handleInput("pw");
        modal.handleInput("\t");
      }
      modal.handleInput("\r");
      if (commandShown) {
        assert.deepEqual(
          results,
          [{ approved: true, values: Object.fromEntries(secretNames.map((n) => [n, "pw"])) }],
          `Enter must approve while the command is shown (${label})`,
        );
      } else {
        assert.deepEqual(results, [], `Enter must NOT approve while the command is hidden (${label})`);
        // The guard is esc/deny-only: esc still resolves.
        modal.handleInput("\x1b");
        assert.deepEqual(results, [{ approved: false }], `esc must still deny (${label})`);
      }
    }
  }
});

// ---------------------------------------------------------------------------
// T11: fail-closed approval until a bounded render shows the command
// (verifier advisory 1 on ec9b230): lastMaxRows is undefined until the first
// render and approvalBlocked returned false then, so Enter before any render
// approved. A render with unknown (undefined) height also re-opens the hole:
// the modal rendered unlimited while Pi's overlay maxHeight "80%" still clips,
// so the command can be hidden while Enter approves. Esc keeps denying in
// every state.
// ---------------------------------------------------------------------------

test("T11: Enter before any render does not approve; Esc still denies", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("tok");
  modal.handleInput("\r"); // would approve on the old guard
  assert.deepEqual(results, []);
  modal.handleInput("\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

test("T11: a render with unknown height re-blocks approval and explains why", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("tok");
  modal.render(60, 3); // too small: command hidden
  modal.render(60); // height unknown again: the overlay still clips
  modal.handleInput("\r");
  assert.deepEqual(results, []);
  const text = strip(modal.render(60).join("\n"));
  assert.ok(text.includes("height unknown"), "missing unknown-height explanation");
  assert.ok(text.toLowerCase().includes("esc"), "missing esc hint");
  modal.handleInput("\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

test("T11: kitty and keypad Enter on a too-small buttons box do not approve", () => {
  const { modal, results } = makeModal({ command: "echo hi" });
  modal.render(60, 7); // buttons threshold is 8: too-small box
  modal.handleInput("\x1b[13u"); // kitty enter
  modal.handleInput("\x1b[57414u"); // keypad enter
  assert.deepEqual(results, []);
  modal.handleInput("\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

test("T11: Enter on [Deny] in the small box does not resolve; Esc denies", () => {
  const { modal, results } = makeModal({ command: "echo hi" });
  modal.render(60, 7); // too-small box
  modal.handleInput("\t"); // -> Deny
  modal.handleInput("\r"); // Enter on Deny: blocked like Run
  assert.deepEqual(results, []);
  modal.handleInput("\x1b");
  assert.deepEqual(results, [{ approved: false }]);
});

test("T11: shrinking the box blocks approval; growing it back re-enables", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.render(60, 20); // bounded, command shown
  modal.render(60, 7); // shrunk below the command threshold
  modal.handleInput("tok\r");
  assert.deepEqual(results, []);
  modal.render(60, 20); // bounded and showing the command again
  modal.handleInput("\r");
  assert.deepEqual(results, [{ approved: true, values: { API_TOKEN: "tok" } }]);
});

// ---------------------------------------------------------------------------
// T13: non-finite render height fails closed (verifier advisory on T11,
// 0728c77): render(w, NaN) left lastMaxRows as NaN, and `NaN <
// minHeightShowingCommand(...)` is false, so Enter approved although the
// command was not properly shown. Any non-finite or non-positive maxRows
// (NaN, Infinity, -Infinity, 0, negatives) must count as an unknown height:
// approval blocked, unknown-height hint lines shown. Esc keeps denying.
// ---------------------------------------------------------------------------

const BAD_MAX_ROWS: ReadonlyArray<[string, number]> = [
  ["NaN", NaN],
  ["Infinity", Infinity],
  ["-Infinity", -Infinity],
  ["0", 0],
  ["-3", -3],
];

for (const [label, badMaxRows] of BAD_MAX_ROWS) {
  test(`T13: render(60, ${label}) blocks approval like an unknown height; Esc denies`, () => {
    const { modal, results } = makeModal({ command: "echo hi" });
    modal.render(60, badMaxRows);
    // The box must say the height is unknown and that esc cancels, exactly
    // like the undefined-height render (T11).
    const text = strip(modal.render(60, badMaxRows).join("\n"));
    assert.ok(text.includes("height unknown"), `missing unknown-height explanation for maxRows=${label}`);
    assert.ok(text.toLowerCase().includes("esc"), `missing esc hint for maxRows=${label}`);
    modal.handleInput("\r"); // would approve if the guard leaked the bad height
    assert.deepEqual(results, [], `Enter must not approve after render(60, ${label})`);
    modal.handleInput("\x1b");
    assert.deepEqual(results, [{ approved: false }], `esc must still deny after render(60, ${label})`);
  });
}

const ENTER_FORMS: ReadonlyArray<[string, string]> = [
  ["\\r", "\r"],
  ["\\n", "\n"],
  ["kitty enter \\x1b[13u", "\x1b[13u"],
  ["keypad enter \\x1b[57414u", "\x1b[57414u"],
];

for (const [label, enter] of ENTER_FORMS) {
  test(`T13: ${label} never approves across bounded, unknown and too-small renders`, () => {
    const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
    modal.render(60, 20); // bounded and showing the command, field still empty
    modal.handleInput(enter);
    assert.deepEqual(results, [], `${label} must not approve with an empty field (bounded render)`);
    modal.render(60); // height unknown again
    modal.handleInput(enter);
    assert.deepEqual(results, [], `${label} must not approve after render(60)`);
    modal.render(60, 3); // too small: command hidden
    modal.handleInput(enter);
    assert.deepEqual(results, [], `${label} must not approve in a too-small box`);
    modal.handleInput("\x1b");
    assert.deepEqual(results, [{ approved: false }], `${label} state must still deny on esc`);
  });
}

test("T13: a bounded render(60, 20) after a NaN render re-enables approval", () => {
  const { modal, results } = makeModal({ secretNames: ["API_TOKEN"] });
  modal.handleInput("tok");
  modal.render(60, NaN);
  modal.handleInput("\r");
  assert.deepEqual(results, [], "Enter must not approve after render(60, NaN)");
  modal.render(60, 20); // bounded and showing the command again
  modal.handleInput("\r");
  assert.deepEqual(results, [{ approved: true, values: { API_TOKEN: "tok" } }]);
});
