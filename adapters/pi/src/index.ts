// Pi extension for nod: registers the `nod_run` tool. Thin glue only — all
// logic lives in the pure modules ./core.ts, ./request.ts, ./masked-input.ts,
// ./approval-modal.ts, ./rpc.ts, ./rpc-approval.ts, ./safety.ts and ./mode.ts
// (loaded with jiti, TypeScript without build).

import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import {
  decodeKittyPrintable,
  isKeyRelease,
  parseKey,
  truncateToWidth,
  visibleWidth,
  wrapTextWithAnsi,
} from "@earendil-works/pi-tui";
import { findCore } from "./core.ts";
import { buildRequest, formatResult, runExecRedacted } from "./request.ts";
import { ApprovalModal, type ApprovalResult } from "./approval-modal.ts";
import { modalKeyFromKeyId } from "./keys.ts";
import { handleRpc } from "./rpc.ts";
import { DENIED_MESSAGE } from "./rpc-approval.ts";
import { modeAllowsTool } from "./mode.ts";

// Exact strings required by the spec (broker-v1.md, T4 detail steps 2 and 4;
// DENIED_MESSAGE is shared with the RPC path in ./rpc-approval.ts).
const NO_UI_MESSAGE =
  "nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.";

export default function (pi: ExtensionAPI) {
  pi.registerTool({
    name: "nod_run",
    label: "nod run",
    description:
      "Run a shell command with secret environment variables injected or via sudo, " +
      "after the user approves it in this chat. The agent only sees the output with " +
      "every secret value redacted.",
    promptSnippet: "nod_run: run commands that need sudo or secrets, with in-chat approval",
    promptGuidelines: [
      "nod_run: it runs a shell command just like bash (same shell syntax, cwd, pipes and redirects); use it instead of bash for anything that needs sudo or a secret.",
      "nod_run: to put a secret into a file, change only the key you need in place (sed for KEY=value files, jq --arg for JSON) instead of rewriting the whole file.",
      "nod_run: reference secrets as $NAME in the command and list the names in secrets.",
      "nod_run: set sudo: true when the command uses sudo.",
      "nod_run: never ask the user to paste a secret in chat; values are typed into a masked prompt.",
    ],
    parameters: Type.Object({
      command: Type.String({
        description: "The shell command to run; refer to secrets as $NAME.",
      }),
      secrets: Type.Optional(
        Type.Array(Type.String(), {
          description: "Env-var names whose values must be injected (asked masked, never stored).",
        }),
      ),
      sudo: Type.Optional(
        Type.Boolean({ description: "True when the command uses sudo." }),
      ),
      timeout_seconds: Type.Optional(
        Type.Number({ description: "Run timeout in seconds (core default: 600)." }),
      ),
    }),
    async execute(_toolCallId, params, signal, _onUpdate, ctx) {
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
    },
  });
}
