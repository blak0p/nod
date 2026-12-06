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

const TITLE = "nod · approve command";
const FOOTER = "tab next • enter run • esc deny";
const BULLET = "•";
const CURSOR = "▏";
const FOCUS_MARK = "›";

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

  constructor(opts: ApprovalModalOptions) {
    this.opts = opts;
    this.fields = [
      ...opts.secretNames.map((name) => ({ name, label: name, input: masked(name) })),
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
    if (this.fields.length === 0) {
      this.handleButtonInput(data);
    } else {
      this.handleFieldInput(data);
    }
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

  private handleFieldInput(data: string): void {
    switch (data) {
      case "\t":
      case "\x1b[B": // down
        this.focus = (this.focus + 1) % this.fields.length;
        return;
      case "\x1b[Z": // shift+tab
      case "\x1b[A": // up
        this.focus = (this.focus - 1 + this.fields.length) % this.fields.length;
        return;
      case "\r":
      case "\n": {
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
        return;
      }
      case "\x1b":
        this.deny();
        return;
      default:
        this.fields[this.focus].input.handleInput(data);
    }
  }

  private handleButtonInput(data: string): void {
    switch (data) {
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
    for (const line of wrap(this.opts.command, wrapWidth)) {
      rows.push({ plain: `  ${line}` });
    }
    rows.push({ plain: "" });
    rows.push({ plain: `cwd: ${this.opts.cwd}`, style: (t) => theme.fg("muted", t) });
    const secrets = this.opts.secretNames.length > 0
      ? this.opts.secretNames.join(", ")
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