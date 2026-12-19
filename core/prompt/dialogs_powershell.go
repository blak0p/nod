package prompt

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"nod/core/osadapter"
)

// collectApprovalWindows opens the ONE full-detail approval window of the
// request through a PowerShell program: the fixed WinForms script from the
// osadapter runs with -NoProfile -NonInteractive (-STA for Windows
// PowerShell), and the rendered detail plus the JSON field labels travel as
// environment data (NOD_APPROVAL_DETAIL, NOD_APPROVAL_FIELDS), never inside
// the script source (S4). Run prints the values as a UTF-8 JSON array on
// stdout with exit 0; Deny/cancel or any failure exits non-zero with no
// output. The Go side parses strictly — malformed output, a wrong value count
// or a non-zero exit fails closed with no values.
//
// On WSL the resolved program is the Windows powershell.exe through interop:
// the texts reach that process only when WSLENV lists them, so the WSLENV
// merge the credential dialog uses (S7) is appended here too.
func collectApprovalWindows(ctx context.Context, program string, ap Approval, fields []string) (map[string]string, string, error) {
	argv, env, ok := osadapter.WindowsApprovalArgv(program, approvalDetail(ap), fields)
	if !ok {
		// The dispatch accepted the base name but the builder did not: fail
		// closed rather than fall back to the generic contract.
		return nil, "", fmt.Errorf("%w: approval dialog program %q is not a supported PowerShell program", ErrWindowUnavailable, filepath.Base(program))
	}
	if osadapter.Current().Platform() == osadapter.PlatformWSL {
		env = append(env, osadapter.WSLApprovalDialogEnv(os.Getenv)...)
	}
	cmd, err := newCommand(ctx, argv[0], argv[1:]...)
	if err != nil {
		return nil, "", err
	}
	if env != nil {
		setExtraEnv(cmd, env)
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
