// Registration of the two nod tools (S1) for the Pi extension. Pure module:
// no Pi package import. src/index.ts passes the Pi API, the typebox `Type`
// builder, the real core calls and the pi-tui functions, so node --test can
// exercise this through stubs and the source stays free of Pi dependencies.

import { createExecute } from "./tool.ts";
import type { NodCoreDeps, NodToolKind, ToolDeps } from "./tool.ts";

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
 * Pi package: `deps` (pi-tui functions) defaults to empty because it is only
 * reached by the TUI modal path, never at registration time.
 */
export function registerNodTools(
  api: NodToolApi,
  Type: TypeBuilder,
  core: NodCoreDeps,
  deps: ToolDeps = {} as ToolDeps,
): void {
  api.registerTool({
    name: "nod_sudo",
    label: "nod sudo",
    description:
      "Run a shell command as root (sudo). The command is executed elevated even when it does not start with `sudo`. " +
      "Use your normal shell tool or bash for anything that does not need root.",
    promptSnippet: "nod_sudo: run one command as root through nod's approval window",
    promptGuidelines: [
      "nod_sudo: runs a shell command just like bash; use your normal shell tool for anything that does not need root.",
      "nod_sudo: the command runs as root even when it does not start with sudo; nod's window is the only approval.",
    ],
    parameters: Type.Object({
      command: Type.String({ description: "The shell command to run as root." }),
      timeout_seconds: Type.Optional(
        Type.Number({ description: "Run timeout in seconds (core default: 600)." }),
      ),
    }),
    execute: createExecute(deps, "sudo" as NodToolKind, core),
  });

  api.registerTool({
    name: "nod_secrets",
    label: "nod secrets",
    description:
      "Run a shell command with secret environment variables injected. Refer to each secret as $NAME in the command " +
      "and list the names in `secrets`. Use your normal shell tool or bash for anything that does not need secrets.",
    promptSnippet: "nod_secrets: run one command with named secrets through nod's approval window",
    promptGuidelines: [
      "nod_secrets: runs a shell command just like bash; use your normal shell tool for anything that does not need secrets.",
      "nod_secrets: reference a secret as $NAME in the command and list the names in `secrets`; values are typed into nod's masked window.",
      "nod_secrets: to put a secret into a file, change only the key you need in place (sed for KEY=value files, jq --arg for JSON).",
      "nod_secrets: never ask the user to paste a secret in chat.",
    ],
    parameters: Type.Object({
      command: Type.String({ description: "The shell command to run; refer to secrets as $NAME." }),
      secrets: Type.Array(Type.String(), {
        minItems: 1,
        description: "Env-var names whose values must be injected (asked masked, never stored).",
      }),
      timeout_seconds: Type.Optional(
        Type.Number({ description: "Run timeout in seconds (core default: 600)." }),
      ),
    }),
    execute: createExecute(deps, "secrets" as NodToolKind, core),
  });
}
/* eslint-enable @typescript-eslint/no-explicit-any */
