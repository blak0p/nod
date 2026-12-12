// Body of the two nod tools (mode gate, RPC branch, TUI modal path), kept free
// of any Pi package import (typebox, @earendil-works/*) so node --test can load
// it: src/tools.ts builds one execute per tool (kind "sudo" | "secrets") and
// src/index.ts injects the pi-tui functions and the real core it needs.

import { findCore } from "./core.ts";
import { buildRequest, formatResult, runExecRedacted } from "./request.ts";
import type { CoreResponse } from "./core.ts";
import { ApprovalModal, type ApprovalResult } from "./approval-modal.ts";
import { modalKeyFromKeyId } from "./keys.ts";
import { handleRpc } from "./rpc.ts";
import { CANCELLED_MESSAGE } from "./rpc.ts";
import { DENIED_MESSAGE } from "./rpc-approval.ts";
import { findUnsafeCommandChar, findUnsafeCommandLayout, validateSecretNames } from "./safety.ts";
import { modeAllowsTool } from "./mode.ts";

// Exact string required by the spec for the non-interactive refusal
// (broker-v1.md, T4 detail steps 2 and 4): kept unchanged even though the tools
// are now split, so the print/json/subagent behaviour and its tests are stable.
export const NO_UI_MESSAGE =
  "nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.";

/** The two nod tools share one execute factory; the kind selects the request. */
export type NodToolKind = "sudo" | "secrets";

/** The pi-tui functions the TUI modal path uses (injected by src/tools.ts). */
export interface ToolDeps {
  decodeKittyPrintable: (data: string) => string | undefined;
  isKeyRelease: (data: string) => boolean;
  parseKey: (data: string) => string | undefined;
  truncateToWidth: any;
  visibleWidth: any;
  wrapTextWithAnsi: any;
}

/**
 * Injectable core calls (tests); the defaults are the real ones from
 * core.ts/request.ts. Either field may be omitted.
 */
export interface NodCoreDeps {
  findCore?: (env?: NodeJS.ProcessEnv) => Promise<{ bin: string; version: unknown }>;
  runExecRedacted?: (
    bin: string,
    request: unknown,
    secretValues: string[],
    signal?: AbortSignal,
  ) => Promise<CoreResponse>;
}

interface ValidatedParams {
  command: string;
  secrets?: string[];
  timeoutSeconds?: number;
}

/**
 * Structural validation of the tool arguments, before anything else runs (the
 * error always starts with "invalid input: " and nothing is spawned). The
 * fail-closed screening on top of it (terminal control characters,
 * invisible/bidi Unicode, layout padding, secret-name rules) runs through
 * safety.ts on BOTH paths before the core probe and the window: handleRpc in
 * RPC mode, and the TUI branch of this execute with the same error messages.
 */
function validateParams(kind: NodToolKind, params: unknown): ValidatedParams {
  const p = (params ?? {}) as Record<string, unknown>;
  const command = p.command;
  if (typeof command !== "string" || command.trim() === "") {
    throw new Error("invalid input: command must be a non-empty string");
  }

  let timeoutSeconds: number | undefined;
  if (p.timeout_seconds !== undefined) {
    const t = p.timeout_seconds;
    if (typeof t !== "number" || !Number.isFinite(t) || t < 0) {
      throw new Error("invalid input: timeout_seconds must be a non-negative number");
    }
    timeoutSeconds = t;
  }

  let secrets: string[] | undefined;
  if (kind === "secrets") {
    const raw = p.secrets;
    if (!Array.isArray(raw) || raw.length < 1) {
      throw new Error("invalid input: secrets must be a non-empty array of names");
    }
    for (const name of raw) {
      if (typeof name !== "string" || name.trim() === "") {
        throw new Error("invalid input: each secret name must be a non-empty string");
      }
    }
    secrets = raw as string[];
  }

  return { command, secrets, timeoutSeconds };
}

/* eslint-disable @typescript-eslint/no-explicit-any */
export function createExecute(deps: ToolDeps, kind: NodToolKind, core?: NodCoreDeps) {
  const { decodeKittyPrintable, isKeyRelease, parseKey, truncateToWidth, visibleWidth, wrapTextWithAnsi } = deps;
  return async (_toolCallId: unknown, params: unknown, signal: AbortSignal | undefined, _onUpdate: unknown, ctx: any) => {
    // S4: no interactive UI (print/json modes, subagents): refuse. The TUI and
    // RPC modes (Gentle Shell Desktop runs Pi with --mode rpc) proceed.
    if (!modeAllowsTool(ctx.hasUI, ctx.mode)) {
      throw new Error(NO_UI_MESSAGE);
    }

    const { command, secrets, timeoutSeconds } = validateParams(kind, params);
    const secretNames = kind === "secrets" ? (secrets ?? []) : [];
    const sudo = kind === "sudo";

    const findCoreFn = core?.findCore ?? findCore;
    const execFn = core?.runExecRedacted ?? runExecRedacted;

    if (ctx.mode === "rpc") {
      // S4: no Pi-side approval at all. The request carries secret NAMES/flags
      // only (collect_secrets / collect_sudo_password); the core's native
      // window is the only Run/Deny, and it collects the values itself.
      const text = await handleRpc(
        { command, cwd: ctx.cwd, secretNames, sudo, timeoutSeconds, signal },
        { findCore: findCoreFn, runExecRedacted: execFn },
      );
      return { content: [{ type: "text", text }], details: {} };
    }

    // TUI path: screen the command and the secret NAMES exactly like RPC mode
    // (handleRpc), BEFORE the core probe and the modal: a command that could
    // render differently than it runs, or a hostile secret name, never reaches
    // nod's window (same error messages as the RPC path).
    const unsafeChar = findUnsafeCommandChar(command);
    if (unsafeChar !== null) throw new Error(unsafeChar);
    const unsafeLayout = findUnsafeCommandLayout(command);
    if (unsafeLayout !== null) throw new Error(unsafeLayout);
    const invalidNames = validateSecretNames(secretNames);
    if (invalidNames !== null) throw new Error(invalidNames);

    // TUI path: find the core and check protocol v1 before the modal.
    const { bin } = await findCoreFn();

    // One centered overlay per call (S4, S14): the exact, complete command
    // (S3), one masked field per secret name plus the sudo password (S2),
    // and Esc = explicit denial (S10). Values live only in memory. The modal
    // IS the approval: there is no separate confirm before or after it.
    let modalDeny: (() => void) | undefined;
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
          // unknown, pass undefined: the modal then fails closed (T11).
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
            // Recognized named keys map to the modal's key tokens, whether the
            // terminal sends legacy sequences or kitty CSI-u ones. Everything
            // else falls through: the modal decodes chunked input, bracketed
            // paste and kitty printable text itself.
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

    // Aborting the tool call resolves the approval as deny (S10). The factory
    // runs synchronously inside ctx.ui.custom, so modalDeny is set.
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
      secrets: kind === "secrets" ? result.values : undefined,
      sudoPassword: kind === "sudo" ? result.sudoPassword : undefined,
      timeoutSeconds,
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
      resp = await execFn(bin, request, secretValues, signal);
    } catch (err) {
      if (signal?.aborted) {
        // The command already started: it may have had partial effects.
        throw new Error(CANCELLED_MESSAGE);
      }
      throw err; // already redacted by runExecRedacted
    }

    const text = formatResult(resp, secretValues);
    return { content: [{ type: "text", text }], details: {} };
  };
}
/* eslint-enable @typescript-eslint/no-explicit-any */
