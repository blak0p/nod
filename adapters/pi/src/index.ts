// Pi extension for nod: registers the two tools `nod_sudo` and `nod_secrets`.
// Thin glue only — all logic lives in the pure modules ./tools.ts, ./tool.ts,
// ./core.ts, ./request.ts, ./safety.ts and ./mode.ts (loaded with jiti,
// TypeScript without build). This file is the only place that touches the Pi
// packages. There is no approval UI here: the core's window is the approval.

import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { Type } from "typebox";
import { findCore, runExec } from "./core.ts";
import { registerNodTools } from "./tools.ts";

export default function (pi: ExtensionAPI) {
  registerNodTools(pi, Type, { findCore, runExec });
}
