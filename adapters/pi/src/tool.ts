// Body of the nod_run tool (mode gate, RPC branch, TUI path), kept free of any
// Pi package import (typebox, @earendil-works/*) so node --test can load it:
// src/index.ts injects the pi-tui functions it needs through createExecute.

import { findCore } from "./core.ts";
import { buildRequest, formatResult, runExecRedacted } from "./request.ts";
import { ApprovalModal, type ApprovalResult } from "./approval-modal.ts";
import { modalKeyFromKeyId } from "./keys.ts";
import { handleRpc } from "./rpc.ts";
import { DENIED_MESSAGE } from "./rpc-approval.ts";
import { modeAllowsTool } from "./mode.ts";

// Exact strings required by the spec (broker-v1.md, T4 detail steps 2 and 4;
// DENIED_MESSAGE is shared with the RPC path in ./rpc-approval.ts).
export const NO_UI_MESSAGE =
  "nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.";

/** The pi-tui functions the TUI path uses (injected by src/index.ts). */
export interface ToolDeps {
  decodeKittyPrintable: (data: string) => string | undefined;
  isKeyRelease: (data: string) => boolean;
  parseKey: (data: string) => string | undefined;
  truncateToWidth: any;
  visibleWidth: any;
  wrapTextWithAnsi: any;
}

/* eslint-disable @typescript-eslint/no-explicit-any */
export function createExecute(deps: ToolDeps) {
  const { decodeKittyPrintable, isKeyRelease, parseKey, truncateToWidth, visibleWidth, wrapTextWithAnsi } = deps;
  return async (_toolCallId: unknown, params: unknown, signal: AbortSignal | undefined, _onUpdate: unknown, ctx: any) => {
    const { command, secrets: secretNames = [], sudo = false, timeout_seconds } = params as {
      command: string;
      secrets?: string[];
      sudo?: boolean;
      timeout_seconds?: number;
    };

    // No interactive UI (print/json modes, subagents): refuse (S4). The TUI
    // and RPC modes (Gentle Shell Desktop runs Pi with --mode rpc) proceed.
    if (!modeAllowsTool(ctx.hasUI, ctx.mode)) {
      throw new Error(NO_UI_MESSAGE);
    }

    if (ctx.mode === "rpc") {
      // RPC mode (pi-rpc-mode S2/S3/S5): approval through ctx.ui.select
      // (Deny first) and secrets/sudo password collected by the core in the
      // native masked dialog — ctx.ui.input is not masked, so values never
      // transit Pi. handleRpc is pure; everything Pi-specific is injected.
      const text = await handleRpc(
        {
          command,
          cwd: ctx.cwd,
          secretNames,
          sudo,
          timeoutSeconds: timeout_seconds,
          signal,
          ui: ctx.ui,
        },
      );
      return { content: [{ type: "text", text }], details: {} };
    }

    // Find the core and check protocol v1 before anything else runs.
    const { bin } = await findCore();

    // One centered overlay per call (S4, S14): the exact, complete command
    // (S3), one masked field per secret name plus the sudo password (S2),
    // and Esc = explicit denial (S10). Values live only in memory.
    // Set by the factory below; the abort listener uses it to deny.
    let modalDeny: (() => void) | undefined;
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const pending = ctx.ui.custom<ApprovalResult>((tui: any, theme: any, _keybindings: any, done: (value: ApprovalResult) => void) => {
      const modal = new ApprovalModal({
        command,
        cwd: ctx.cwd,
        secretNames,
        sudo,
        theme,
        wrap: wrapTextWithAnsi,
        visibleWidth,
        truncate: truncateToWidth,
        onResolve: (result) => done(result),
      });
      modalDeny = () => modal.deny();
      return {
        render(width: number): string[] {
          // Bound the overlay height like its maxHeight "80%": never render
          // past 80% of the terminal rows. When the terminal rows are
          // unknown, pass undefined: the modal then fails closed (T11) — it
          // blocks approval and tells the user why — because the overlay
          // still clips at 80% of an unknown height.
          const rows = tui?.terminal?.rows;
          const maxRows =
            typeof rows === "number" && rows > 0
              ? Math.max(1, Math.floor(rows * 0.8))
              : undefined;
          return modal.render(width, maxRows);
        },
        handleInput(data: string): void {
          // Key-release events carry no action (kitty protocol flag 2).
          if (!isKeyRelease(data)) {
            // Recognized named keys (enter, escape, tab, shift+tab, arrows,
            // pageUp/pageDown, backspace) map to the modal's key tokens,
            // whether the terminal sends legacy sequences or kitty CSI-u
            // ones. Everything else falls through: the modal decodes chunked
            // input, bracketed paste and kitty printable text itself.
            const keyId = parseKey(data);
            const token = keyId === undefined ? undefined : modalKeyFromKeyId(keyId);
            const printable = decodeKittyPrintable(data);
            modal.handleInput(token ?? printable ?? data);
          }
          tui.requestRender?.();
        },
        invalidate(): void {},
      };
    }, {
      overlay: true,
      overlayOptions: { anchor: "center", width: "60%", minWidth: 50, maxHeight: "80%" },
    });

    // Aborting the tool call resolves the approval as deny (S10). The
    // factory runs synchronously inside ctx.ui.custom, so modalDeny is set.
    const onAbort = () => modalDeny?.();
    if (signal?.aborted) {
      modalDeny?.();
    } else {
      signal?.addEventListener("abort", onAbort, { once: true });
    }
    let result: ApprovalResult;
    try {
      result = await pending;
    } finally {
      signal?.removeEventListener("abort", onAbort);
    }
    if (!result.approved) {
      throw new Error(DENIED_MESSAGE);
    }

    const request = buildRequest({
      command,
      cwd: ctx.cwd,
      secrets: result.values,
      sudoPassword: result.sudoPassword,
      timeoutSeconds: timeout_seconds,
    });
    // Defense in depth: redact the secret values again before returning, and
    // redact every error the run throws (R1-002). Tool args, content and
    // details are persisted: none may hold a secret.
    const secretValues = [
      ...Object.values(result.values),
      ...(result.sudoPassword ? [result.sudoPassword] : []),
    ];
    // The tool signal kills the core child on abort.
    let resp;
    try {
      resp = await runExecRedacted(bin, request, secretValues, signal);
    } catch (err) {
      if (signal?.aborted) {
        // The command already started: it may have had partial effects.
        throw new Error("Cancelled: the command was stopped while running and may have partially run.");
      }
      throw err; // already redacted by runExecRedacted
    }

    const text = formatResult(resp, secretValues);
    return { content: [{ type: "text", text }], details: {} };
  };
}
