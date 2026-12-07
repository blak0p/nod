// Centered approval modal for the nod_run tool (broker-v1 T6).
// Pure module: no imports from @earendil-works/* or typebox, so node --test
// can run it directly. Renders a rounded box styled ONLY through the injected
// theme (the user's configured Pi theme applies), wraps the exact full command
// (never truncated, S3), collects masked values through MaskedInput, and
// resolves `{ approved: true, values }` or `{ approved: false }` (Esc = deny,
// S10). All layout is computed from plain-text widths, so a theme that adds
// markup never widens a line.

import { MaskedInput } from "./masked-input.ts";
import { isKittyReleaseEvent, normalizeEscapeSequence } from "./keys.ts";

export type ApprovalColor = "accent" | "muted" | "warning";

/** Minimal theme surface; index.ts passes the Pi theme. */
export interface ModalTheme {
  fg(color: ApprovalColor, text: string): string;
  bold(text: string): string;
}

export type ApprovalResult =
  | { approved: true; values: Record<string, string>; sudoPassword?: string }
  | { approved: false };

export interface ApprovalModalOptions {
  /** The exact, complete command — wrapped, never truncated (S3). */
  command: string;
  cwd: string;
  /** Secret env-var names; one masked field per name. */
  secretNames: string[];
  sudo: boolean;
  theme: ModalTheme;
  /** Word wrapper, e.g. wrapTextWithAnsi from @earendil-works/pi-tui. */
  wrap: (text: string, width: number) => string[];
  /** Visible width of plain text, e.g. visibleWidth from @earendil-works/pi-tui. */
  visibleWidth: (text: string) => number;
  /** Truncate plain text to a width, e.g. truncateToWidth from @earendil-works/pi-tui. */
  truncate: (text: string, width: number) => string;
  onResolve: (result: ApprovalResult) => void;
}

/**
 * Escape C0 (U+0000-U+001F), DEL (U+007F) and C1 (U+0080-U+009F) control
 * characters as visible text (`\t`, `\n`, `\r`, `\xNN`) so the approved text
 * cannot differ from what runs (R1-001). Display-only: the value sent to the
 * core stays unchanged.
 */
export function escapeControlChars(text: string): string {
  let out = "";
  for (const ch of text) {
    const cp = ch.codePointAt(0) as number;
    if (ch === "\t") out += "\\t";
    else if (ch === "\n") out += "\\n";
    else if (ch === "\r") out += "\\r";
    else if (cp < 0x20 || cp === 0x7f || (cp >= 0x80 && cp <= 0x9f)) {
      out += `\\x${cp.toString(16).padStart(2, "0")}`;
    } else {
      out += ch;
    }
  }
  return out;
}

const TITLE = "nod · approve command";
const FOOTER = "tab next • enter run • esc deny";
const BULLET = "•";
const CURSOR = "▏";
const FOCUS_MARK = "›";
const PASTE_START = "\x1b[200~";
const PASTE_END = "\x1b[201~";

interface Field {
  /** Secret env-var name, or undefined for the sudo password field. */
  name?: string;
  label: string;
  input: MaskedInput;
}

/** One box row: plain text for layout, optional style for rendering. */
interface Row {
  plain: string;
  style?: (text: string) => string;
}

/**
 * Single source of truth for the height budget (S3, review finding
 * R3-blocked-formula-duplicated): the smallest box height at which the command
 * viewport still shows (>= 2 rows). 5 is the fixed rows (top border, header,
 * blank, footer, bottom); with more than one field the fields collapse to one
 * focused row plus the muted counter row, otherwise they take a single row.
 * render()'s too-small decision and the approvalBlocked guard MUST both use
 * this helper so "command shown" and "Enter approves" can never drift apart.
 */
function minHeightShowingCommand(nFields: number): number {
  return 5 + (nFields > 1 ? 2 : 1) + 2;
}

export class ApprovalModal {
  private readonly opts: ApprovalModalOptions;
  private readonly fields: Field[];
  private focus = 0;
  private buttonFocus = 0; // 0 = Run, 1 = Deny
  private settled = false;
  private pending = "";
  // Command-viewport scroll state (T8), recomputed on every render.
  private scrollY = 0;
  private scrollable = false;
  private middleCount = 0;
  private contentH = 0;
  // maxRows of the last bounded render; gates approval (R1-001, T11).
  private lastMaxRows?: number;

  constructor(opts: ApprovalModalOptions) {
    this.opts = opts;
    this.fields = [
      // Field labels are shown in the modal: escape control chars (R1-001).
      // `name` (used to key the values map) stays the raw secret name.
      ...opts.secretNames.map((name) => ({
        name,
        label: escapeControlChars(name),
        input: masked(escapeControlChars(name)),
      })),
      ...(opts.sudo ? [{ label: "sudo password", input: masked("sudo password") }] : []),
    ];
  }

  /** True when at least one masked field is shown. */
  get hasFields(): boolean {
    return this.fields.length > 0;
  }

  /** Feed raw terminal input (printable text, control keys, bracketed paste). */
  handleInput(data: string): void {
    if (this.settled) return;
    this.pending += data;
    this.drain();
  }

  /** Resolve as deny; used when the tool call is aborted. Idempotent. */
  deny(): void {
    this.settle({ approved: false });
  }

  /**
   * Render the full overlay; every line is exactly padded/truncated to `width`.
   * `maxRows` (optional, unlimited when omitted) bounds the total line count
   * (T8/R1-001): 5 fixed rows (top, header, blank, footer, bottom) + fields +
   * a command viewport of >= 2 rows. A non-finite or non-positive maxRows
   * (NaN, Infinity, -Infinity, 0, negatives) counts as an unknown height
   * (T13, fail closed): the guard must never see a height it cannot compare. When all fields
   * don't fit they collapse to the focused one plus a muted `field N of M`
   * counter; a too-small box blocks approval (approvalBlocked). An unknown
   * height (maxRows omitted, T11) also blocks approval and the rendered box
   * says why: the overlay can still clip the command while it renders
   * unlimited.
   */
  render(width: number, maxRows?: number): string[] {
    const w = Math.max(1, Math.floor(width));
    const inner = Math.max(1, w - 4); // content width between "│ " and " │"
    const { theme } = this.opts;
    // T13 (verifier advisory on T11): a non-finite or non-positive maxRows
    // (NaN, Infinity, -Infinity, 0, negatives) is an unknown height, never a
    // bound: `NaN < minHeightShowingCommand(...)` is false, which would let
    // Enter approve while the command is not properly shown. Fail closed.
    const m = maxRows === undefined || !Number.isFinite(maxRows) || maxRows <= 0
      ? undefined
      : Math.max(0, Math.floor(maxRows));
    this.lastMaxRows = m;

    // Height budget (R1-001): viewport >= 2 rows; fields collapse when they don't fit.
    const n = this.fields.length;
    const fullFieldRows = Math.max(1, n); // buttons mode: one button row
    const needFull = 5 + fullFieldRows + 2;
    const needCollapsed = minHeightShowingCommand(n);
    if (m !== undefined && m < needCollapsed) {
      // Too-small box: the command cannot be shown, so approval is blocked.
      this.scrollable = false;
      this.contentH = 0;
      return [
        this.renderTop(w),
        this.frame("terminal too small to show the command", (t) => theme.fg("warning", t), inner),
        this.frame("enlarge the terminal or press esc", (t) => theme.fg("muted", t), inner),
        this.renderBottom(w),
      ].slice(0, m);
    }
    const collapsed = n > 1 && m !== undefined && m < needFull;
    const fieldRows = collapsed ? 2 : fullFieldRows;

    const { header, middle, fields } = this.sections(inner, collapsed);
    const top = this.renderTop(w);
    const bottom = this.renderBottom(w);
    const headerLine = this.frame(header.plain, header.style, inner);
    const fieldLines = fields.map((row) => this.frame(row.plain, row.style, inner));
    const blankLine = this.frame("", undefined, inner);
    const footerLine = (scrolling: boolean) => this.frame(
      scrolling ? `${FOOTER} • pgup/pgdn scroll` : FOOTER,
      (t) => theme.fg("muted", t),
      inner,
    );

    let viewport: string[];
    let scrolling = false;
    if (m === undefined) {
      this.scrollable = false;
      this.contentH = 0;
      viewport = middle.map((row) => this.frame(row.plain, row.style, inner));
    } else {
      const viewportH = m - 5 - fieldRows; // >= 2 by construction above
      this.middleCount = middle.length;
      const maxScroll = Math.max(0, middle.length - viewportH);
      this.scrollY = Math.max(0, Math.min(this.scrollY, maxScroll));
      scrolling = middle.length > viewportH;
      this.scrollable = scrolling;
      if (!scrolling) {
        this.contentH = 0;
        // Everything fits: the whole middle renders, no indicator.
        viewport = middle.map((row) => this.frame(row.plain, row.style, inner));
      } else {
        // The indicator takes one viewport row; the command keeps >= 1 row.
        this.contentH = viewportH - 1;
        const window = middle.slice(this.scrollY, this.scrollY + this.contentH);
        viewport = window.map((row) => this.frame(row.plain, row.style, inner));
        const parts: string[] = [];
        if (this.scrollY > 0) parts.push(`↑ ${this.scrollY}`);
        const below = Math.max(0, middle.length - (this.scrollY + this.contentH));
        if (below > 0) parts.push(`↓ ${below}`);
        if (parts.length > 0) {
          viewport.push(
            this.frame(`${parts.join(" · ")} more`, (t) => theme.fg("muted", t), inner),
          );
        }
      }
    }

    return [
      top,
      headerLine,
      // T11: with an unknown height the overlay can still clip the command
      // while this box renders unlimited, so approval is blocked; say why
      // and that esc cancels (too-small hint style).
      ...(m === undefined
        ? [
            this.frame("terminal height unknown: the command may be cut off", (t) => theme.fg("warning", t), inner),
            this.frame("approval blocked — press esc to cancel", (t) => theme.fg("muted", t), inner),
          ]
        : []),
      ...viewport,
      ...fieldLines,
      blankLine,
      footerLine(scrolling),
      bottom,
    ];
  }

  // True when the most recent render did not show the command: a too-small
  // box (R1-001), or any state without a known bounded height — before the
  // first render, or after a render with unknown (undefined) height, where
  // Pi's overlay maxHeight "80%" can still clip while the box renders
  // unlimited (T11, fail closed). Enter/Run must not approve in those states;
  // only esc/deny resolves. Shares the height budget with render()'s
  // too-small decision via minHeightShowingCommand (S3, review finding
  // R3-blocked-formula-duplicated).
  private get approvalBlocked(): boolean {
    if (this.lastMaxRows === undefined) return true;
    return this.lastMaxRows < minHeightShowingCommand(this.fields.length);
  }

  /** Scroll the command viewport by one page in `dir` (-1 up, +1 down). */
  private scrollPage(dir: number): void {
    if (!this.scrollable || this.contentH <= 0) return;
    const maxScroll = Math.max(0, this.middleCount - this.contentH);
    this.scrollY = Math.max(0, Math.min(maxScroll, this.scrollY + dir * this.contentH));
  }

  /**
   * Consume pending input key by key (R3): printable text goes to the focused
   * field; an Enter, Tab or Esc inside a multi-character chunk acts as the
   * modal key at its position. A bracketed paste stays one paste unit (its
   * newlines are dropped, never treated as Enter); an incomplete escape or
   * paste waits for the rest of the data.
   */
  private drain(): void {
    while (!this.settled && this.pending.length > 0) {
      if (this.pending.startsWith(PASTE_START)) {
        const end = this.pending.indexOf(PASTE_END, PASTE_START.length);
        if (end === -1) return; // wait for the rest of the paste
        const paste = this.pending.slice(PASTE_START.length, end);
        // In no-field mode there is no text field: the paste is dropped.
        if (this.fields.length > 0) {
          this.fields[this.focus].input.insertText(paste);
        }
        this.pending = this.pending.slice(end + PASTE_END.length);
        continue;
      }
      if (this.pending.startsWith(PASTE_END)) {
        // Stray paste terminator: drop it.
        this.pending = this.pending.slice(PASTE_END.length);
        continue;
      }
      if (this.pending[0] === "\x1b") {
        if (this.pending.length === 1) {
          // Bare Escape: deny (S10).
          this.pending = "";
          this.deny();
          continue; // settled: the loop ends
        }
        // The parameter class includes `:` so kitty CSI-u sequences with an
        // event sub-parameter (e.g. `\x1b[13;1:3u`) match here too.
        const csi = /^\x1b\[[0-9;:?]*[ -\/]*[@-~]/.exec(this.pending);
        if (csi) {
          const seq = csi[0];
          this.pending = this.pending.slice(seq.length);
          if (isKittyReleaseEvent(seq)) continue; // key release: no action
          // Normalize kitty CSI-u keys to the legacy tokens key() handles;
          // unrecognized sequences fall through to the focused field, which
          // ignores escape sequences.
          this.key(normalizeEscapeSequence(seq) ?? seq);
          continue;
        }
        if (/^\x1b[^[]/.test(this.pending)) {
          // Complete two-character escape sequence: ignore it.
          this.pending = this.pending.slice(2);
          continue;
        }
        return; // incomplete escape sequence: wait for more data
      }
      const ch = this.pending[0];
      this.pending = this.pending.slice(1);
      this.key(ch);
    }
  }

  /** One key: a single character or a complete escape sequence. */
  private key(k: string): void {
    if (this.fields.length === 0) {
      this.buttonKey(k);
      return;
    }
    switch (k) {
      case "\t":
      case "\x1b[B": // down
        this.focus = (this.focus + 1) % this.fields.length;
        return;
      case "\x1b[Z": // shift+tab
      case "\x1b[A": // up
        this.focus = (this.focus - 1 + this.fields.length) % this.fields.length;
        return;
      case "\x1b[5~": // pageUp: scroll the command viewport
        this.scrollPage(-1);
        return;
      case "\x1b[6~": // pageDown: scroll the command viewport
        this.scrollPage(1);
        return;
      case "\r":
      case "\n":
        this.submitOrMove();
        return;
      case "\x1b":
        this.deny();
        return;
      default:
        // Printable text and editing keys go to the focused field.
        this.fields[this.focus].input.handleInput(k);
    }
  }

  /** Enter: submit when every field is filled, else focus the first empty one. */
  private submitOrMove(): void {
    if (this.approvalBlocked) return; // too-small box: never approve (R1-001)
    const empty = this.fields.findIndex((f) => f.input.value === "");
    if (empty === -1) {
      const values: Record<string, string> = {};
      let sudoPassword: string | undefined;
      for (const f of this.fields) {
        if (f.name) values[f.name] = f.input.value;
        else sudoPassword = f.input.value;
      }
      this.settle(sudoPassword === undefined
        ? { approved: true, values }
        : { approved: true, values, sudoPassword });
    } else {
      this.focus = empty; // move to the first empty field instead
    }
  }

  private buttonKey(k: string): void {
    switch (k) {
      case "\t":
      case "\x1b[C": // right
        this.buttonFocus = (this.buttonFocus + 1) % 2;
        return;
      case "\x1b[D": // left
      case "\x1b[Z":
        this.buttonFocus = (this.buttonFocus - 1 + 2) % 2;
        return;
      case "\x1b[5~": // pageUp
      case "\x1b[A": // up: no fields, so the arrows scroll the command
        this.scrollPage(-1);
        return;
      case "\x1b[6~": // pageDown
      case "\x1b[B": // down
        this.scrollPage(1);
        return;
      case "\r":
      case "\n":
        if (this.approvalBlocked) return; // too-small box: never approve (R1-001)
        this.settle(this.buttonFocus === 0
          ? { approved: true, values: {} }
          : { approved: false });
        return;
      case "\x1b":
        this.deny();
        return;
      default:
        // No text fields to type into.
        return;
    }
  }

  private settle(result: ApprovalResult): void {
    if (this.settled) return;
    this.settled = true;
    this.opts.onResolve(result);
  }

  private renderTop(w: number): string {
    const { theme, visibleWidth, truncate } = this.opts;
    const prefix = `╭─ ${TITLE} `;
    const suffix = ` esc ─╮`;
    const fill = Math.max(0, w - visibleWidth(prefix) - visibleWidth(suffix));
    let plain = `${prefix}${"─".repeat(fill)}${suffix}`;
    if (visibleWidth(plain) > w) plain = truncate(plain, w);
    return theme.fg("accent", plain);
  }

  private renderBottom(w: number): string {
    const { theme } = this.opts;
    return theme.fg("accent", `╰${"─".repeat(Math.max(0, w - 2))}╯`);
  }

  /** One box row: plain text for layout, optional style for rendering. */
  private frame(
    plain: string,
    style: ((text: string) => string) | undefined,
    inner: number,
  ): string {
    const { theme, visibleWidth, truncate } = this.opts;
    const accentBorder = theme.fg("accent", "│");
    let content: string;
    if (visibleWidth(plain) > inner) {
      content = truncate(plain, inner);
    } else {
      content = style ? style(plain) : plain;
      content += " ".repeat(Math.max(0, inner - visibleWidth(plain)));
    }
    return `${accentBorder} ${content} ${accentBorder}`;
  }

  /**
   * The modal content split into layout sections (T8): the "Command" header and
   * the field/buttons area are always visible; `middle` (the wrapped command and
   * the muted info lines) is the scrollable viewport when the box is height-bounded.
   */
  private sections(inner: number, collapsed: boolean): { header: Row; middle: Row[]; fields: Row[] } {
    const { theme, wrap } = this.opts;
    const wrapWidth = Math.max(1, inner - 2); // two-space indent
    const middle: Row[] = [];
    // T9: each \n of the command starts a new display row, marked with a
    // muted ↵ at the end of the row before the break (so trailing newlines
    // and empty lines stay visible). Split BEFORE escaping: every segment is
    // then escaped (R1-001), so \r, \t and the other control characters stay
    // escaped and no raw control byte — never a raw \r — reaches a row.
    const segments = this.opts.command.split("\n");
    segments.forEach((segment, i) => {
      const lastSegment = i === segments.length - 1;
      const wrapped = wrap(escapeControlChars(segment), wrapWidth);
      wrapped.forEach((line, j) => {
        if (!lastSegment && j === wrapped.length - 1) {
          // End of a logical line: show the break as a muted ↵.
          middle.push({
            plain: `  ${line} ↵`,
            // Composed from the plain text; frame() falls back to `plain`
            // when the box is too narrow for the styled form.
            style: () => `  ${line} ${theme.fg("muted", "↵")}`,
          });
        } else {
          middle.push({ plain: `  ${line}` });
        }
      });
    });
    middle.push({ plain: "" });
    middle.push({ plain: `cwd: ${this.opts.cwd}`, style: (t) => theme.fg("muted", t) });
    const secrets = this.opts.secretNames.length > 0
      ? this.opts.secretNames.map(escapeControlChars).join(", ")
      : "none";
    middle.push({ plain: `secrets: ${secrets}`, style: (t) => theme.fg("muted", t) });
    middle.push({ plain: `sudo: ${this.opts.sudo ? "yes" : "no"}`, style: (t) => theme.fg("muted", t) });
    if (this.opts.sudo) {
      middle.push({ plain: "⚠ runs as root", style: (t) => theme.fg("warning", t) });
    }
    middle.push({ plain: "" });

    const fields: Row[] = [];
    if (this.fields.length > 0) {
      // R1-001: when fields don't fit, show only the focused one (Tab/Shift+Tab
      // still move focus; the shown field follows) plus a muted counter row.
      const indices = collapsed ? [this.focus] : this.fields.map((_, i) => i);
      for (const i of indices) {
        const field = this.fields[i];
        const focused = i === this.focus;
        const bullets = BULLET.repeat(field.input.value.length);
        const plain = `${focused ? FOCUS_MARK : " "} ${field.label}  ${bullets}${focused ? CURSOR : ""}`;
        fields.push({ plain, style: focused ? (t) => theme.fg("accent", t) : undefined });
      }
      if (collapsed) {
        fields.push({ plain: `field ${this.focus + 1} of ${this.fields.length}`, style: (t) => theme.fg("muted", t) });
      }
    } else {
      const run = this.buttonFocus === 0
        ? theme.fg("accent", theme.bold("[ Run ]"))
        : theme.fg("muted", "[ Run ]");
      const deny = this.buttonFocus === 1
        ? theme.fg("accent", theme.bold("[ Deny ]"))
        : theme.fg("muted", "[ Deny ]");
      fields.push({
        plain: "  [ Run ]   [ Deny ]",
        // Composed from fixed button labels; frame() drops the style and
        // falls back to plain text when the box is too narrow for them.
        style: () => `  ${run}   ${deny}`,
      });
    }

    return { header: { plain: "Command", style: (t) => theme.bold(t) }, middle, fields };
  }
}

// Enter/Esc never reach MaskedInput (the modal intercepts them), so its
// callbacks cannot fire; keep them inert to make that explicit.
function masked(label: string): MaskedInput {
  return new MaskedInput({ label, onSubmit: () => {}, onCancel: () => {} });
}