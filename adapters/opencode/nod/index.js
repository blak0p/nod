// Entry point OpenCode loads for the nod plugin (S1). A plugin directory
// without package.json resolves to this file's `index.js` (L4.6, verified
// against the installed OpenCode v2.5.0), so this directory deliberately
// carries NO package.json — the test harness lives one level up.
//
// `Plugin.define` is the identity function (L4.3) and the loader only checks
// the `{ id, setup }` shape (spike section (a): a plugin that imports nothing
// loads fine), so the definition is exported directly — loading never depends
// on `@opencode/plugin` resolving from this install location (verifier
// finding 4).

import { createNodPlugin } from "./src/plugin.js";

export default createNodPlugin();