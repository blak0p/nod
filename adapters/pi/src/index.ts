// Pi extension for nod: registers the `nod_run` tool. Thin glue only — all
// logic lives in the pure modules ./core.ts, ./request.ts and
// ./masked-input.ts (loaded with jiti, TypeScript without build).

import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { decodeKittyPrintable } from "@earendil-works/pi-tui";
import { findCore, runExec } from "./core.ts";
import { buildRequest, formatResult } from "./request.ts";
import { MaskedInput } from "./masked-input.ts";

// Exact strings required by the spec (broker-v1.md, T4 detail steps 2 and 4).
const NO_UI_MESSAGE =
  "nod_run needs the interactive Pi UI to ask for approval; it never runs from subagents or print mode.";
const DENIED_MESSAGE = "Denied by the user: the command was not run.";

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
      "nod_run: use it instead of bash for anything that needs sudo or a secret.",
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
    async execute(_toolCallId, params, _signal, _onUpdate, ctx) {
      const { command, secrets: secretNames = [], sudo = false, timeout_seconds } = params as {
        command: string;
        secrets?: string[];
        sudo?: boolean;
        timeout_seconds?: number;
      };

      // Without an interactive TUI there is no way to ask for approval: refuse.
      if (!ctx.hasUI || ctx.mode !== "tui") {
        throw new Error(NO_UI_MESSAGE);
      }

      // Find the core and check protocol v1 before anything else runs.
      const { bin } = await findCore();

      // Approval shows the exact, complete command (S3). Denied: explicit rejection (S10).
      const approval = [
        "Command:",
        command,
        "",
        `cwd: ${ctx.cwd}`,
        `secrets: ${secretNames.length > 0 ? secretNames.join(", ") : "none"}`,
        `sudo: ${sudo ? "yes" : "no"}`,
      ].join("\n");
      const approved = await ctx.ui.confirm("nod_run: approve this command?", approval);
      if (!approved) {
        throw new Error(DENIED_MESSAGE);
      }

      // Secrets are always asked for and never stored (S2): one masked prompt
      // per secret name, one for the sudo password. Values live only in memory.
      const secrets: Record<string, string> = {};
      for (const name of secretNames) {
        const value = await askMasked(ctx, name);
        if (value === undefined) {
          throw new Error(DENIED_MESSAGE);
        }
        secrets[name] = value;
      }
      let sudoPassword: string | undefined;
      if (sudo) {
        const value = await askMasked(ctx, "sudo password");
        if (value === undefined) {
          throw new Error(DENIED_MESSAGE);
        }
        sudoPassword = value;
      }

      const request = buildRequest({
        command,
        cwd: ctx.cwd,
        secrets,
        sudoPassword,
        timeoutSeconds: timeout_seconds,
      });
      const resp = await runExec(bin, request);

      // Defense in depth: redact the secret values again before returning.
      // Tool args, content and details are persisted: none may hold a secret.
      const secretValues = [...Object.values(secrets), ...(sudoPassword ? [sudoPassword] : [])];
      const text = formatResult(resp, secretValues);
      return { content: [{ type: "text", text }], details: {} };
    },
  });
}

/**
 * Masked entry via ctx.ui.custom (ctx.ui.input has no masking): bullets only,
 * Enter submits, Escape cancels. Resolves undefined when cancelled.
 */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
async function askMasked(ctx: any, label: string): Promise<string | undefined> {
  return ctx.ui.custom<string | undefined>((tui: any, theme: any, _keybindings: any, done: (value: string | undefined) => void) => {
    const state = new MaskedInput({
      label,
      onSubmit: (value: string) => done(value),
      onCancel: () => done(undefined),
    });
    return {
      render(width: number): string[] {
        return [
          ...state.render(width).map((line: string) => theme.fg("accent", line)),
          theme.fg("muted", "Enter submits, Esc cancels"),
        ];
      },
      handleInput(data: string): void {
        const printable = decodeKittyPrintable(data);
        state.handleInput(printable ?? data);
        tui.requestRender?.();
      },
      invalidate(): void {},
    };
  });
}
