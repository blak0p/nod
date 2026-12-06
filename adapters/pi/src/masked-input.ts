// Masked secret entry state machine. Pure module: no imports from
// @earendil-works/* or typebox, so node --test can run it directly.
//
// The value is never rendered: only one `•` per character. Enter submits
// (an empty value is not accepted), Escape cancels, Backspace deletes.
// Values live only in memory for the duration of the call.

export interface MaskedInputOptions {
  /** Shown by render (e.g. the secret name, or "sudo password"). */
  label: string;
  onSubmit: (value: string) => void;
  onCancel: () => void;
}

const PASTE_START = "\x1b[200~";
const PASTE_END = "\x1b[201~";
const BULLET = "•";

export class MaskedInput {
  private buf = "";
  private pending = "";
  private finished = false;
  private readonly opts: MaskedInputOptions;

  constructor(opts: MaskedInputOptions) {
    this.opts = opts;
  }

  /** The typed value so far (never rendered; bullets only). Read-only use. */
  get value(): string {
    return this.buf;
  }

  /** Feed raw terminal input (printable chars, control keys, bracketed paste). */
  handleInput(data: string): void {
    if (this.finished) return;
    this.pending += data;
    this.drain();
  }

  /**
   * Insert completed bracketed-paste text directly (used by the modal, which
   * owns paste framing). Newlines inside a paste are dropped, never treated
   * as Enter (R3).
   */
  insertText(text: string): void {
    this.buf += text.replace(/[\r\n]/g, "");
  }

  /** Render the label and one bullet per character; never the value. */
  render(width: number): string[] {
    const line = `${this.opts.label}: ${BULLET.repeat(this.buf.length)}`;
    if (width > 0 && line.length > width) {
      return [line.slice(0, width)];
    }
    return [line];
  }

  private drain(): void {
    while (!this.finished && this.pending.length > 0) {
      if (this.pending.startsWith(PASTE_START)) {
        const end = this.pending.indexOf(PASTE_END, PASTE_START.length);
        if (end === -1) return; // wait for the rest of the paste
        // Newlines inside a paste are dropped, never treated as Enter (R3).
        this.buf += this.pending.slice(PASTE_START.length, end).replace(/[\r\n]/g, "");
        this.pending = this.pending.slice(end + PASTE_END.length);
        continue;
      }
      if (this.pending.startsWith(PASTE_END)) {
        // Stray paste terminator: drop it.
        this.pending = this.pending.slice(PASTE_END.length);
        continue;
      }
      if (this.pending.startsWith("\x1b")) {
        if (this.pending.length === 1) {
          // Bare Escape: cancel.
          this.pending = "";
          this.cancel();
          return;
        }
        const csi = /^\x1b\[[0-9;?]*[ -\/]*[@-~]/.exec(this.pending);
        if (csi) {
          // Complete escape/CSI sequence for another key: ignore it.
          this.pending = this.pending.slice(csi[0].length);
          continue;
        }
        if (/^\x1b[^[]/.test(this.pending)) {
          // Complete two-character escape sequence: ignore it.
          this.pending = this.pending.slice(2);
          continue;
        }
        // Incomplete escape sequence: wait for more data.
        return;
      }
      const ch = this.pending[0];
      this.pending = this.pending.slice(1);
      if (ch === "\r" || ch === "\n") {
        if (this.buf.length > 0) {
          const value = this.buf;
          this.finished = true;
          this.opts.onSubmit(value);
        }
        // An empty value is not accepted: keep listening.
      } else if (ch === "\x7f" || ch === "\b") {
        this.buf = this.buf.slice(0, -1);
      } else if (ch >= " ") {
        // Printable character (code point >= 0x20).
        this.buf += ch;
      }
      // Other control characters are ignored.
    }
  }

  private cancel(): void {
    this.finished = true;
    this.opts.onCancel();
  }
}
