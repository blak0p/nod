// Key normalization for the nod_run approval modal (broker-v1 T8).
// Pure module: no imports from @earendil-works/* or typebox, so node --test
// can run it directly. Maps kitty keyboard protocol sequences (and the legacy
// sequences the modal already handles) to the raw key tokens the modal
// dispatches, so Enter/Esc/Tab/Shift+Tab/arrows/PageUp/PageDown/Backspace work
// whether the terminal sends legacy sequences or kitty CSI-u sequences.

// Legacy tokens the modal handles directly (also passed through unchanged).
const LEGACY_TOKENS = new Set([
  "\t", "\r", "\n", "\x1b", "\x1b[Z", "\x7f",
  "\x1b[A", "\x1b[B", "\x1b[C", "\x1b[D",
  "\x1b[5~", "\x1b[6~",
]);

// Kitty CSI-u parameter groups:
// \x1b[<codepoint>[:<shifted>[:<base>]];<mod>[:<event>]u
const KITTY_U = /^\x1b\[(\d+)(?::(\d*))?(?::(\d+))?(?:;(\d+))?(?::(\d+))?u$/;
// Arrows with modifiers: \x1b[1;<mod>[:<event>][ABCD]
const KITTY_ARROW = /^\x1b\[1;(\d+)(?::(\d+))?([ABCD])$/;
// Function keys: \x1b[<num>[:<event>][;mod]~ (legacy pageUp/pageDown form)
const FUNC_TILDE = /^\x1b\[(\d+)(?:;(\d+))?(?::(\d+))?~$/;

// Modifier bits in the kitty protocol (value - 1). Only shift and the lock
// bits are actionable here; ctrl/alt/super combos have no modal action.
const SHIFT = 1;
const LOCK_MASK = 64 + 128;

// Kitty reports functional keys in a private use area (flag 4); map the ones
// the modal cares about to legacy tokens.
const KITTY_PUA_TOKENS: Record<number, string> = {
  57414: "\r", // keypad enter
  57417: "\x1b[D", // left
  57418: "\x1b[C", // right
  57419: "\x1b[A", // up
  57420: "\x1b[B", // down
  57421: "\x1b[5~", // pageUp
  57422: "\x1b[6~", // pageDown
};

/**
 * Map a Pi key identifier (from parseKey/matchesKey, e.g. "enter",
 * "shift+tab", "pageDown") to the raw token the approval modal dispatches.
 * Returns undefined for keys with no modal action (printable text, ctrl/alt
 * combos, home/end, ...), so the caller can fall through to text handling.
 */
export function modalKeyFromKeyId(keyId: string): string | undefined {
  switch (keyId) {
    case "enter":
    case "return":
      return "\r";
    case "escape":
    case "esc":
      return "\x1b";
    case "tab":
      return "\t";
    case "shift+tab":
      return "\x1b[Z";
    case "up":
      return "\x1b[A";
    case "down":
      return "\x1b[B";
    case "left":
      return "\x1b[D";
    case "right":
      return "\x1b[C";
    case "pageUp":
      return "\x1b[5~";
    case "pageDown":
      return "\x1b[6~";
    case "backspace":
      return "\x7f";
    default:
      return undefined;
  }
}

/**
 * True for kitty key-release events (event type 3, e.g. `\x1b[13;1:3u`).
 * Bracketed paste content is never a release, even when it contains
 * ":3"-like text (mirrors pi-tui's isKeyRelease guard).
 */
export function isKittyReleaseEvent(data: string): boolean {
  if (data.includes("\x1b[200~")) return false;
  return /:3(u|~|[A-DF-QS])/.test(data);
}

/**
 * Normalize a complete escape/CSI sequence to the modal's key token.
 * Handles kitty CSI-u keys (including printable text and the functional PUA
 * range) and passes the legacy tokens through. Returns undefined when the
 * sequence has no modal action (release events, ctrl/alt/super modifiers,
 * unknown keys); the caller then routes it to the focused field, which
 * ignores escape sequences.
 */
export function normalizeEscapeSequence(data: string): string | undefined {
  if (LEGACY_TOKENS.has(data)) return data;

  const u = KITTY_U.exec(data);
  if (u) {
    const codepoint = Number.parseInt(u[1] as string, 10);
    const shifted = u[2] !== undefined && u[2] !== "" ? Number.parseInt(u[2], 10) : undefined;
    const mod = u[4] ? Number.parseInt(u[4], 10) - 1 : 0;
    const event = u[5] ? Number.parseInt(u[5], 10) : 1;
    if (event === 3) return undefined; // release: never an action
    if ((mod & ~(SHIFT | LOCK_MASK)) !== 0) return undefined; // ctrl/alt/super
    const pua = KITTY_PUA_TOKENS[codepoint];
    if (pua !== undefined) return pua;
    const shiftOn = (mod & SHIFT) !== 0;
    switch (codepoint) {
      case 27: return "\x1b"; // escape
      case 9: return shiftOn ? "\x1b[Z" : "\t"; // tab / shift+tab
      case 13:
      case 10: return "\r"; // enter / line feed
      case 127: return "\x7f"; // backspace
      case 32: return " "; // space
    }
    if (codepoint >= 32 && codepoint <= 126) {
      const ch = String.fromCharCode(codepoint);
      if (shiftOn) {
        if (shifted !== undefined && shifted >= 32 && shifted <= 126) {
          return String.fromCharCode(shifted);
        }
        return ch >= "a" && ch <= "z" ? ch.toUpperCase() : ch;
      }
      return ch;
    }
    return undefined;
  }

  const arrow = KITTY_ARROW.exec(data);
  if (arrow) {
    const mod = Number.parseInt(arrow[1] as string, 10) - 1;
    const event = arrow[2] ? Number.parseInt(arrow[2], 10) : 1;
    if (event === 3) return undefined; // release
    if (mod !== 0) return undefined; // shifted/ctrl/alt arrows: no modal action
    return { A: "\x1b[A", B: "\x1b[B", C: "\x1b[C", D: "\x1b[D" }[arrow[3] as string];
  }

  const fn = FUNC_TILDE.exec(data);
  if (fn) {
    const num = Number.parseInt(fn[1] as string, 10);
    const mod = fn[2] ? Number.parseInt(fn[2], 10) - 1 : 0;
    const event = fn[3] ? Number.parseInt(fn[3], 10) : 1;
    if (event === 3) return undefined; // release
    if (mod !== 0) return undefined;
    if (num === 5) return "\x1b[5~"; // pageUp
    if (num === 6) return "\x1b[6~"; // pageDown
    return undefined;
  }

  return undefined;
}
