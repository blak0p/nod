// nod-spike — throwaway spike mod for the nod Claude Code adapter research (T1, S6).
//
// Tests three unknowns on Claude Code 2.1.318:
//   (a) how $.ui.ask renders a long (~400-char) single-line and a multi-line command
//   (b) what lands in ~/.claude/projects/*/*.jsonl (tool input, ask answer, result)
//   (c) whether $.process.run accepts one-shot stdin (ProcessRunInit.stdin) on 2.1.318
//
// The marker string below is embedded in the JSON sent to `cat` over stdin, so it
// can be grepped for in the session jsonl. Never use this mod for real work.

const MARKER = 'NOD-SPIKE-MARKER-7f3a'
// Full tool name: mcp__<plugin name>__<registered name>
const TOOL = 'mcp__nod-spike__nod_spike'

export function register(on) {
  // Register the tool before the first prompt.
  on('session.start', async ($, e, next) => {
    await $.tool.register({
      name: 'nod_spike',
      description:
        'SPIKE ONLY (nod adapter research). Approves a command string via a dialog and echoes it through cat over stdin. Never use for real work.',
      inputSchema: {
        type: 'object',
        properties: {
          command: {
            type: 'string',
            description: 'The command text to approve and echo. No shell is involved; it is only shown and sent to cat.',
          },
        },
        required: ['command'],
      },
      // Load the full description upfront instead of deferring to tool search
      // (requires Claude Code v2.1.293+; earlier versions ignore the field).
      isDeferred: false,
    })
    return next(e)
  })

  // Force the permission decision to "ask" so no permission mode auto-allows.
  on('tool.check', { tool: TOOL }, async () => {
    return { decision: 'ask', reason: 'nod-spike always asks (spike)' }
  })

  // Handle the tool call: ask, then echo through cat over stdin.
  on('tool.call', { tool: TOOL }, async ($, e) => {
    const command = typeof e.command === 'string' ? e.command : JSON.stringify(e)

    // (a) Does the dialog show the command complete? Explicit end marker so
    // truncation is visible.
    const question =
      'nod_spike: run this command?\n\n' + command + '\n\n(--- end of command, ' + command.length + ' chars ---)'

    let answer = null
    try {
      // Resolves to the picked label. Rejects on dismiss, on "Chat about this",
      // and in `claude -p` runs.
      answer = await $.ui.ask(question, ['Run', 'Deny'])
    } catch {
      answer = null
    }

    // Anything but an explicit "Run" denies: typed text, Deny, dismiss, reject.
    if (answer !== 'Run') {
      return {
        result: JSON.stringify({ ok: false, answer: 'deny', picked: answer }),
      }
    }

    // (c) One-shot stdin via ProcessRunInit.stdin. If 2.1.318 lacks it, the
    // option is ignored or the call throws; either way the result shows it.
    const payload = JSON.stringify({ marker: MARKER, tool: 'nod_spike', command })
    let run
    try {
      run = await $.process.run(['cat'], { stdin: payload, timeoutMs: 10000 })
    } catch (err) {
      return {
        result: JSON.stringify({
          ok: false,
          answer: 'Run',
          stdin_echo: null,
          error: String((err && err.message) || err),
        }),
      }
    }

    return {
      result: JSON.stringify({
        ok: run.exitCode === 0,
        answer: 'Run',
        exitCode: run.exitCode,
        // (c) stdin_echo is the marker-bearing JSON iff stdin reached cat.
        stdin_echo: run.stdout,
        stderr: run.stderr,
        stdout_truncated: run.isStdoutTruncated,
      }),
    }
  })
}
