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
import { createExecute } from "./tool.ts";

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
    execute: createExecute({
      decodeKittyPrintable,
      isKeyRelease,
      parseKey,
      truncateToWidth,
      visibleWidth,
      wrapTextWithAnsi,
    }),
  });
}
