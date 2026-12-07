# nod-spike — Claude Code adapter spike (T1 / S6)

Throwaway mod for recording evidence about Claude Code **2.1.318** before building the
real `nod_run` adapter. It registers the tool `mcp__nod-spike__nod_spike` (input:
`command` string), forces the permission decision to `ask`, shows the full command in a
`$.ui.ask` dialog with `Run`/`Deny`, and on `Run` echoes a JSON payload — containing the
marker `NOD-SPIKE-MARKER-7f3a` — through `cat` via one-shot stdin
(`$.process.run(['cat'], { stdin })`).

Do not use this mod for real work, and do not put secrets in it.

## Install (option 1 — simplest, one session only)

No install step: `--plugin-dir` loads the plugin directory for a single session
without installing it. Requires Claude Code v2.1.287+ (you have 2.1.318; check with
`claude --version`).

From the repo root, in a trusted directory, start an interactive session in **default**
permission mode (not `--dangerously-skip-permissions` / bypass, not `claude -p`):

```bash
claude --plugin-dir ./adapters/claude-code/spike/nod-spike
```

If a transcript line at startup says the mod didn't load, see
https://code.claude.com/docs/en/plugins/mods/troubleshoot ("Find out why a mod does nothing").
You can also sanity-check the plugin first: `claude plugin validate ./adapters/claude-code/spike/nod-spike`
(last line should read `✔ Validation passed`).

## Install (option 2 — local marketplace, persists across sessions)

1. Create a marketplace directory somewhere outside the repo and copy the plugin into it:

   ```bash
   mkdir -p ~/cc-spike-market/.claude-plugin ~/cc-spike-market/plugins
   cp -r <repo>/adapters/claude-code/spike/nod-spike ~/cc-spike-market/plugins/
   ```

2. Write `~/cc-spike-market/.claude-plugin/marketplace.json`:

   ```json
   {
     "name": "cc-spike-market",
     "description": "Local spike marketplace",
     "owner": { "name": "alejandro" },
     "plugins": [
       { "name": "nod-spike", "source": "./plugins/nod-spike", "description": "nod adapter spike" }
     ]
   }
   ```

3. Register and install:

   ```bash
   claude plugin marketplace add ~/cc-spike-market
   claude plugin install nod-spike@cc-spike-market
   ```

Then start `claude` normally in any trusted directory.

## What to ask Claude, and what to record

Start the session with the mod loaded (either option). Then, one at a time:

### (a) Long and multi-line command rendering in the ask dialog

Prompt 1 (single line, ~400 chars):

```text
Call the tool mcp__nod-spike__nod_spike with command set to exactly this string:
echo AAAAAAAAAA BBBBBBBBBB CCCCCCCCCC DDDDDDDDDDDD EEEEEEEEEE FFFFFFFFFF GGGGGGGGGG HHHHHHHHHH IIIIIIIIII JJJJJJJJJJ KKKKKKKKKK LLLLLLLLLL MMMMMMMMMM NNNNNNNNNN OOOOOOOOOO PPPPPPPPPP QQQQQQQQQQ RRRRRRRRRR SSSSSSSSSS TTTTTTTTTT UUUUUUUUUU VVVVVVVVVV WWWWWWWWWW XXXXXXXXXX YYYYYYYYYY ZZZZZZZZZZ 1111111111 2222222222 3333333333 4444444444 5555555555 6666666666 7777777777 8888888888 9999999999 0000000000 END-OF-400-CHAR-MARKER
```

Prompt 2 (multi-line, 15 lines):

```text
Call the tool mcp__nod-spike__nod_spike with command set to exactly this 15-line string (keep the newlines):
line 01 AAAA
line 02 BBBB
line 03 CCCC
line 04 DDDD
line 05 EEEE
line 06 FFFF
line 07 GGGG
line 08 HHHH
line 09 IIII
line 10 JJJJ
line 11 KKKK
line 12 LLLL
line 13 MMMM
line 14 NNNN
line 15 ENDMULTILINE7f3a
```

For each, when the `$.ui.ask` dialog appears, record:

- Is the whole command visible, including the trailing `(--- end of command, N chars ---)`
  line and the stated char count? Can you scroll? Screenshot if needed.
- For the multi-line case: are the 15 lines preserved, collapsed, or wrapped?
- Then answer **Run** the first time and **Deny** the second (or dismiss with Esc) so
  both paths get exercised.

### (b) What lands in the session jsonl, and what the model sees

After the calls above, in your shell:

```bash
grep -l "NOD-SPIKE-MARKER-7f3a" ~/.claude/projects/*/*.jsonl
grep -o "NOD-SPIKE-MARKER-7f3a" ~/.claude/projects/*/*.jsonl | sort | uniq -c
grep -c "nod_spike" ~/.claude/projects/*/*.jsonl
```

Record which jsonl files matched and what the matching lines contain: the tool input
(`command`), the tool result (`stdin_echo` with the marker), and whether the ask
question/answer ("Run"/"Deny") appear anywhere. Also ask Claude in-session:
*"quote verbatim what your last nod_spike tool result contained"* — that is what the
model sees. Conclusion for S6b: no secret value may ever appear in these locations.

### (c) Does stdin work on 2.1.318?

Look at the tool result Claude reports after a **Run** answer (it is also in the jsonl):

```json
{ "ok": true, "answer": "Run", "exitCode": 0, "stdin_echo": "{\"marker\":\"NOD-SPIKE-MARKER-7f3a\",...}", "stderr": "", ... }
```

- `stdin_echo` non-empty and containing `NOD-SPIKE-MARKER-7f3a` → `ProcessRunInit.stdin`
  works on 2.1.318; the adapter's one-shot `input` plan (S5) is viable via `$.process.run`.
- `stdin_echo` empty, or an `error` field present → stdin is not available this way; the
  fallback is `$.process.spawn` with `ProcessSpawnRequest.input` (present in the current
  type declarations; also unverified on 2.1.318) or a core-side relay — record which
  field failed and the exact error/result text.

Bonus: to confirm the fail-closed path, run `claude -p "call mcp__nod-spike__nod_spike with command 'echo p-test'" --plugin-dir ./adapters/claude-code/spike/nod-spike`
— `$.ui.ask` rejects in `-p` runs, so the result must be `{ ok: false, answer: "deny" }`.

## Uninstall

- Option 1 (`--plugin-dir`): nothing is installed; closing the session removes it.
- Option 2 (marketplace):

  ```bash
  claude plugin uninstall nod-spike
  claude plugin marketplace remove cc-spike-market
  ```

  Then delete `~/cc-spike-market/`.

This whole `spike/` directory is throwaway: after the evidence is recorded in the Log of
`odd/tasks/claude-code-adapter.md`, it can be deleted.
