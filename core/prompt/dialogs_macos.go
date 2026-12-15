package prompt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// jxaApprovalScript is the constant JavaScript for Automation (JXA) script
// of the ONE full-detail approval window on macOS (T3, L20: «NSAlert via
// osascript/JXA with several NSSecureTextField»). osascript runs it with
// `-l JavaScript -e <this script>`; every request text — the title, the full
// detail (command after makeVisible, cwd, secret NAMES, sudo, the runs-as-
// root warning) and one label per masked field — travels as an argv item
// read in `function run(argv)`, NEVER interpolated into this source, so no
// text can inject AppleScript/JavaScript (S4).
//
// The window (built from the Apple docs):
//   - NSApplication.sharedApplication, activation policy accessory (no Dock
//     presence), activated with `activate` when the system responds to it
//     (`activateIgnoringOtherApps:` is deprecated since macOS 14).
//   - NSAlert (https://developer.apple.com/documentation/appkit/nsalert) with
//     messageText (the title) and a short informativeText, and an
//     accessoryView (https://developer.apple.com/documentation/appkit/nsalert/
//     accessoryview) holding the full detail in a read-only, SELECTABLE
//     NSTextView inside an NSScrollView (multi-line kept, monospace) plus one
//     labelled NSSecureTextField per value.
//   - Buttons "Run" (added first, so it is the default button) and "Deny";
//     runModal returning NSAlertFirstButtonReturn (1000) means Run.
//   - The window's initialFirstResponder is the first secure field, so the
//     first value can be typed immediately.
//
// Output: on Run, run() returns JSON.stringify of the value array, which
// osascript prints on stdout, and exits 0; Deny/cancel/any failure throws, so osascript exits non-zero with no
// stdout. The Go side parses strictly and fails closed.
//
// NOT verified on a real Mac (L20: no hardware, no CI runner); built from
// the latest Apple docs and unit-tested on Linux through a fake osascript.
const jxaApprovalScript = "ObjC.import('Cocoa');\n" +
	"function run(argv) {\n" +
	"  var title = argv[0];\n" +
	"  var detail = argv[1];\n" +
	"  var labels = argv.slice(2);\n" +
	"  var app = $.NSApplication.sharedApplication;\n" +
	"  // Accessory: the dialog shows without a Dock presence of its own.\n" +
	"  app.setActivationPolicy($.NSApplicationActivationPolicyAccessory);\n" +
	"  // activateIgnoringOtherApps: is deprecated since macOS 14: call\n" +
	"  // activate when the running system responds to it, else the old one.\n" +
	"  if (app.respondsToSelector($.NSSelectorFromString('activate'))) {\n" +
	"    app.activate();\n" +
	"  } else {\n" +
	"    app.activateIgnoringOtherApps(true);\n" +
	"  }\n" +
	"  var alert = $.NSAlert.alloc.init;\n" +
	"  alert.messageText = title;\n" +
	"  alert.informativeText = 'Review the full command below, then choose Run or Deny.';\n" +
	"  var WIDTH = 620;\n" +
	"  var DETAIL_H = 240;\n" +
	"  var FIELD_H = 56;\n" +
	"  var contentH = DETAIL_H + labels.length * FIELD_H + 8;\n" +
	"  var content = $.NSView.alloc.initWithFrame($.NSMakeRect(0, 0, WIDTH, contentH));\n" +
	"  // The full detail: read-only, selectable, monospace, multi-line kept.\n" +
	"  // Documented setup: a framed NSScrollView with the text view as its\n" +
	"  // document view, as Apple's text-in-scroll-view guide shows.\n" +
	"  var scroll = $.NSScrollView.alloc.initWithFrame($.NSMakeRect(10, contentH - DETAIL_H - 8, WIDTH - 20, DETAIL_H));\n" +
	"  scroll.setHasVerticalScroller(true);\n" +
	"  scroll.setBorderType($.NSBezelBorder);\n" +
	"  var textSize = scroll.contentSize;\n" +
	"  var textView = $.NSTextView.alloc.initWithFrame($.NSMakeRect(0, 0, textSize.width, textSize.height));\n" +
	"  textView.setMinSize($.NSMakeSize(0, textSize.height));\n" +
	"  textView.setMaxSize($.NSMakeSize(1e7, 1e7));\n" +
	"  textView.setVerticallyResizable(true);\n" +
	"  textView.setHorizontallyResizable(false);\n" +
	"  textView.setAutoresizingMask($.NSViewWidthSizable);\n" +
	"  textView.textContainer.setContainerSize($.NSMakeSize(textSize.width, 1e7));\n" +
	"  textView.textContainer.setWidthTracksTextView(true);\n" +
	"  textView.setFont($.NSFont.monospacedSystemFontOfSizeWeight(12, 0));\n" +
	"  textView.setString(detail);\n" +
	"  textView.setEditable(false);\n" +
	"  textView.setSelectable(true);\n" +
	"  scroll.setDocumentView(textView);\n" +
	"  content.addSubview(scroll);\n" +
	"  var firstField = null;\n" +
	"  var fields = [];\n" +
	"  for (var i = 0; i < labels.length; i++) {\n" +
	"    var y = contentH - DETAIL_H - 8 - (i + 1) * FIELD_H;\n" +
	"    var label = $.NSTextField.labelWithString(labels[i]);\n" +
	"    label.setFrame($.NSMakeRect(12, y + 32, WIDTH - 24, 18));\n" +
	"    content.addSubview(label);\n" +
	"    var field = $.NSSecureTextField.alloc.init;\n" +
	"    field.setFrame($.NSMakeRect(12, y + 6, WIDTH - 24, 24));\n" +
	"    content.addSubview(field);\n" +
	"    fields.push(field);\n" +
	"    if (firstField == null) { firstField = field; }\n" +
	"  }\n" +
	"  alert.accessoryView = content;\n" +
	"  // Run first (the default button), then Deny.\n" +
	"  alert.addButtonWithTitle('Run');\n" +
	"  alert.addButtonWithTitle('Deny');\n" +
	"  var alertWindow = alert.window;\n" +
	"  if (firstField != null) { alertWindow.initialFirstResponder = firstField; }\n" +
	"  var response = alert.runModal;\n" +
	"  if (response != $.NSAlertFirstButtonReturn) {\n" +
	"    // Deny or cancel: non-zero exit, no output — nothing runs.\n" +
	"    throw new Error('denied');\n" +
	"  }\n" +
	"  var values = [];\n" +
	"  for (var j = 0; j < fields.length; j++) {\n" +
	"    values.push(ObjC.unwrap(fields[j].stringValue));\n" +
	"  }\n" +
	"  // The values leave in an unambiguous, injection-safe framing: the value\n" +
	"  // run() returns is printed on stdout; console output goes to stderr.\n" +
	"  return JSON.stringify(values);\n" +
	"}\n"

// collectApprovalOsaScript opens the ONE JXA approval window of the request
// through osascript: the constant script runs with `-l JavaScript -e`, and
// the title, the full detail and one label per field travel as argv items
// read in run(argv) — never inside the script source (S4). On Run, run()
// returns the values as a JSON array, which osascript prints on stdout with
// exit 0; Deny/cancel exits non-zero
// with no output. The Go side parses strictly: any malformed output, a value
// count that does not match the fields, or a non-zero exit fails closed with
// no values.
func collectApprovalOsaScript(ctx context.Context, program string, ap Approval, fields []string) (map[string]string, string, error) {
	args := []string{
		"-l", "JavaScript",
		"-e", jxaApprovalScript,
		approvalTitle,
		approvalDetail(ap),
	}
	args = append(args, fields...)
	cmd, err := newCommand(ctx, program, args...)
	if err != nil {
		return nil, "", err
	}
	cmd.Stdin = nil
	out := &boundedBuffer{max: jsonOutputMax(len(fields))}
	cmd.Stdout = out
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, "", fmt.Errorf("%w", ErrPromptTimeout)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
			return nil, "", fmt.Errorf("%w (Deny)", ErrDenied)
		}
		return nil, "", fmt.Errorf("%w (%s: %v)", ErrDenied, filepath.Base(program), runErr)
	}
	values, err := parseApprovalJSON(out.buf, len(fields))
	if err != nil {
		return nil, "", err
	}
	return splitApprovalValues(ap, values)
}

// jsonOutputMax sizes the output bound of a JSON-framed dialog reply: JSON
// escaping can grow one value byte to six ("\u001f"), so the bound carries
// the worst case per value plus the framing. A reply over it is cut and the
// strict parse fails closed.
func jsonOutputMax(nValues int) int {
	return nValues*maxPromptValueBytes*6 + 4096
}

// parseApprovalJSON parses the dialog's stdout as the JSON array of values
// the script prints (JSON.stringify), strictly: anything that is not a JSON
// array of strings with exactly want values is malformed and fails closed —
// the error never carries the output, because a value could be in it.
func parseApprovalJSON(out []byte, want int) ([]string, error) {
	trimmed := strings.TrimRight(string(out), "\r\n")
	if trimmed == "" {
		return nil, fmt.Errorf("%w: approval dialog returned malformed output; nothing was approved", ErrWindowUnavailable)
	}
	var values []string
	if err := json.Unmarshal([]byte(trimmed), &values); err != nil {
		return nil, fmt.Errorf("%w: approval dialog returned malformed output; nothing was approved", ErrWindowUnavailable)
	}
	if len(values) != want {
		return nil, fmt.Errorf("%w: approval dialog returned %d values for %d fields; nothing was approved", ErrWindowUnavailable, len(values), want)
	}
	return values, nil
}
