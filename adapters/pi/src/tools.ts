// Registration of the two nod tools (S1) for the Pi extension. Pure module:
// no Pi package import. src/index.ts passes the Pi API, the typebox `Type`
// builder and the real core calls, so node --test can exercise this through
// stubs and the source stays free of Pi dependencies.

import { createExecute } from "./tool.ts";
import type { NodCoreDeps, NodToolKind } from "./tool.ts";

/* eslint-disable @typescript-eslint/no-explicit-any */
/** The slice of the Pi extension API this module uses. */
export interface NodToolApi {
  registerTool(tool: any): void;
}

/**
 * The typebox builders used to describe the two schemas (the real `Type` from
 * typebox, or a JSON-schema-shaped stub in tests).
 */
export interface TypeBuilder {
  Object(properties: Record<string, unknown>): any;
  String(options?: Record<string, unknown>): any;
  Number(options?: Record<string, unknown>): any;
  Array(items: unknown, options?: Record<string, unknown>): any;
  Optional(schema: unknown): any;
}

/**
 * Register exactly two tools — `nod_sudo` and `nod_secrets` — each with its
 * schema and its execute. Dependencies are injected so this module imports no
 * Pi package.
 */
export function registerNodTools(
  api: NodToolApi,
  Type: TypeBuilder,
  core: NodCoreDeps,
): void {
  api.registerTool({
    name: "nod_sudo",
    label: "nod sudo",
    description:
      "Run a shell command as root (sudo). The command is executed elevated even when it does not start with `sudo`. " +
      "Always give a `reason`: one line saying why you run it. " +
      "Commands run in sh on Linux/macOS and in PowerShell on Windows. Use your normal shell tool or bash for anything that does not need root.",
    promptSnippet: "nod_sudo: run one command as root through nod's approval window",
    promptGuidelines: [
      "nod_sudo: runs a shell command just like bash; use your normal shell tool for anything that does not need root.",
      "nod_sudo: the command runs as root even when it does not start with sudo; nod's window is the only approval.",
      "nod_sudo: write the `reason` yourself, one line of at most 200 characters; the user reads it in the window.",
    ],
    parameters: Type.Object({
      command: Type.String({ description: "The shell command to run as root (sh on Linux/macOS, PowerShell on Windows)." }),
      reason: Type.String({
        description:
          "Why you run this command, written by you: one line, at most 200 characters. The user reads it above the command in nod's approval window.",
      }),
      timeout_seconds: Type.Optional(
        Type.Number({ description: "Run timeout in seconds (core default: 600)." }),
      ),
    }),
    execute: createExecute("sudo" as NodToolKind, core),
  });

  api.registerTool({
    name: "nod_secrets",
    label: "nod secrets",
    description:
      "Run a shell command with secret environment variables injected; list the names in `secrets`. " +
      "Secrets reach the command as environment variables named exactly as requested: reference them as `$NAME` (sh, Linux/macOS) or `$env:NAME` (PowerShell, Windows). Commands run in sh on Linux/macOS and in PowerShell on Windows. Always give a `reason`: one line saying why you run it. Use your normal shell tool or bash for anything that does not need secrets.",
    promptSnippet: "nod_secrets: run one command with named secrets through nod's approval window",
    promptGuidelines: [
      "nod_secrets: runs a shell command just like bash; use your normal shell tool for anything that does not need secrets.",
      "nod_secrets: reference a secret as $NAME (sh) or $env:NAME (PowerShell on Windows) in the command and list the names in `secrets`; nod's own window asks the user for the values; you never see them.",
      "nod_secrets: to put a secret into a file, change only the key you need in place (sed for KEY=value files, jq --arg for JSON).",
      "nod_secrets: write the `reason` yourself, one line of at most 200 characters; the user reads it in the window.",
      "nod_secrets: never ask the user to paste a secret in chat.",
    ],
    parameters: Type.Object({
      command: Type.String({ description: "The shell command to run, in sh on Linux/macOS or PowerShell on Windows; reference secrets as $NAME (sh) or $env:NAME (PowerShell)." }),
      reason: Type.String({
        description:
          "Why you run this command, written by you: one line, at most 200 characters. The user reads it above the command in nod's approval window.",
      }),
      secrets: Type.Array(Type.String(), {
        minItems: 1,
        description: "Env-var names whose values must be injected, exactly as the command references them (nod asks the user in its own window; never stored).",
      }),
      timeout_seconds: Type.Optional(
        Type.Number({ description: "Run timeout in seconds (core default: 600)." }),
      ),
    }),
    execute: createExecute("secrets" as NodToolKind, core),
  });
}
/* eslint-enable @typescript-eslint/no-explicit-any */
