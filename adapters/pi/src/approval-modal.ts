// Centered approval modal for the nod_run tool (broker-v1 T6).
// Pure module: no imports from @earendil-works/* or typebox, so node --test
// can run it directly. Renders a rounded box styled ONLY through the injected
// theme (the user's configured Pi theme applies), wraps the exact full command
// (never truncated, S3), collects masked values through MaskedInput, and
// resolves `{ approved: true, values }` or `{ approved: false }` (Esc = deny,
// S10). All layout is computed from plain-text widths, so a theme that adds
// markup never widens a line.

import { MaskedInput } from "./masked-input.ts";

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

export class ApprovalModal {
  private readonly opts: ApprovalModalOptions;
  private readonly fields: Field[];
  private focus = 0;
  private buttonFocus = 0; // 0 = Run, 1 = Deny
  private settled = false;
  private pending = "";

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

  /** Render the full overlay; every line is exactly padded/truncated to `width`. */
  render(width: number): string[] {
    const w = Math.max(1, Math.floor(width));
    const inner = Math.max(1, w - 4); // content width between "│ " and " │"

    const lines: string[] = [this.renderTop(w)];
    for (const row of this.contentRows(inner)) {
      lines.push(this.frame(row.plain, row.style, inner));
    }
    lines.push(this.renderBottom(w));
    return lines;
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
        const csi = /^\x1b\[[0-9;?]*[ -\/]*[@-~]/.exec(this.pending);
        if (csi) {
          this.key(csi[0]);
          this.pending = this.pending.slice(csi[0].length);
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
      case "\r":
      case "\n":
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

  private contentRows(inner: number): { plain: string; style?: (text: string) => string }[] {
    const { theme, wrap } = this.opts;
    const rows: { plain: string; style?: (text: string) => string }[] = [];

    rows.push({ plain: "Command", style: (t) => theme.bold(t) });
    const wrapWidth = Math.max(1, inner - 2); // two-space indent
    // Escape before wrapping so no raw control byte reaches any line (R1-001).
    for (const line of wrap(escapeControlChars(this.opts.command), wrapWidth)) {
      rows.push({ plain: `  ${line}` });
    }
    rows.push({ plain: "" });
    rows.push({ plain: `cwd: ${this.opts.cwd}`, style: (t) => theme.fg("muted", t) });
    const secrets = this.opts.secretNames.length > 0
      ? this.opts.secretNames.map(escapeControlChars).join(", ")
      : "none";
    rows.push({ plain: `secrets: ${secrets}`, style: (t) => theme.fg("muted", t) });
    rows.push({ plain: `sudo: ${this.opts.sudo ? "yes" : "no"}`, style: (t) => theme.fg("muted", t) });
    if (this.opts.sudo) {
      rows.push({ plain: "⚠ runs as root", style: (t) => theme.fg("warning", t) });
    }
    rows.push({ plain: "" });

    if (this.fields.length > 0) {
      this.fields.forEach((field, i) => {
        const focused = i === this.focus;
        const bullets = BULLET.repeat(field.input.value.length);
        const plain = `${focused ? FOCUS_MARK : " "} ${field.label}  ${bullets}${focused ? CURSOR : ""}`;
        rows.push({ plain, style: focused ? (t) => theme.fg("accent", t) : undefined });
      });
    } else {
      const run = this.buttonFocus === 0
        ? theme.fg("accent", theme.bold("[ Run ]"))
        : theme.fg("muted", "[ Run ]");
      const deny = this.buttonFocus === 1
        ? theme.fg("accent", theme.bold("[ Deny ]"))
        : theme.fg("muted", "[ Deny ]");
      const plain = "  [ Run ]   [ Deny ]";
      rows.push({
        plain,
        // Composed from fixed button labels; frame() drops the style and
        // falls back to plain text when the box is too narrow for them.
        style: () => `  ${run}   ${deny}`,
      });
    }

    rows.push({ plain: "" });
    rows.push({ plain: FOOTER, style: (t) => theme.fg("muted", t) });
    return rows;
  }
}

// Enter/Esc never reach MaskedInput (the modal intercepts them), so its
// callbacks cannot fire; keep them inert to make that explicit.
function masked(label: string): MaskedInput {
  return new MaskedInput({ label, onSubmit: () => {}, onCancel: () => {} });
}