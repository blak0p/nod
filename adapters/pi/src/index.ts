// Pi extension for nod: registers the two tools `nod_sudo` and `nod_secrets`.
// Thin glue only — all logic lives in the pure modules ./tools.ts, ./tool.ts,
// ./core.ts, ./request.ts, ./masked-input.ts, ./approval-modal.ts, ./rpc.ts,
// ./rpc-approval.ts, ./safety.ts and ./mode.ts (loaded with jiti, TypeScript
// without build). This file is the only place that touches the Pi packages.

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
import { runExecRedacted } from "./request.ts";
import { registerNodTools } from "./tools.ts";

export default function (pi: ExtensionAPI) {
  registerNodTools(
    pi,
    Type,
    { findCore, runExecRedacted },
    {
      decodeKittyPrintable,
      isKeyRelease,
      parseKey,
      truncateToWidth,
      visibleWidth,
      wrapTextWithAnsi,
    },
  );
}
