package prompt

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"nod/core/identity"
	"nod/core/window"
)

// useChainForTests is false in every real build. Only a build made with
// `-tags nodtestchain` (chain_testtag.go) sets it, so the core test suites
// that build the nod binary and drive it with fake dialog programs keep
// working without a display: there is no environment variable or flag that
// can switch the window off at run time.
var useChainForTests = false

// Factual labels of the window, in the fixed order of S7.
const (
	factProgram = "Programa"
	factFolder  = "Carpeta"
	factSecrets = "Secretos"
	factRoot    = "Root"
)

// CollectApproval shows the core's approval window (S7) and returns the
// collected secret values by name and the sudo password. The window is the
// ONLY approval (S7, S9): when it cannot open, the error is
// ErrWindowUnavailable naming what to install and nothing is collected —
// there is no fallback to a system dialog. Deny, Esc, closing the window, a
// command over the fixed limit, or any failure also collects nothing. The
// window lock (S3) is held only while the window is open. The errors never
// contain a value.
func CollectApproval(ctx context.Context, ap Approval) (map[string]string, string, error) {
	if useChainForTests {
		return collectApprovalChain(ctx, ap)
	}
	fields := ap.fields()
	if len(fields) == 0 {
		return nil, "", errors.New("approval request has no values to collect")
	}
	if err := CheckCommandLimit(ap); err != nil {
		return nil, "", err
	}
	unlock, err := acquireWindowLock(ctx)
	if err != nil {
		// A cancel/timeout while waiting keeps its context error; any other
		// lock failure means the window cannot open: fail closed (S7).
		if ctx.Err() == nil {
			err = fmt.Errorf("%w: %v", ErrWindowUnavailable, err)
		}
		return nil, "", err
	}
	defer unlock()
	res, err := window.Open(ctx, approvalPage(ap))
	if err != nil {
		return nil, "", windowError(err)
	}
	if !res.Approved {
		return nil, "", fmt.Errorf("%w: the approval window was denied or closed", ErrDenied)
	}
	if len(res.Values) != len(fields) {
		return nil, "", fmt.Errorf("%w: the approval window returned %d values for %d fields; nothing was approved", ErrWindowUnavailable, len(res.Values), len(fields))
	}
	for _, v := range res.Values {
		if v == "" {
			return nil, "", fmt.Errorf("%w: an empty value was returned; nothing was approved", ErrDenied)
		}
	}
	return splitValues(ap, res.Values)
}

// windowError maps an opener failure: a context error keeps its identity
// (the runner decides between cancel and timeout from it); anything else
// means the window could not open.
func windowError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, window.ErrUnavailable):
		return fmt.Errorf("%w: %s", ErrWindowUnavailable, strings.TrimPrefix(err.Error(), window.ErrUnavailable.Error()+": "))
	}
	return fmt.Errorf("%w: %v", ErrWindowUnavailable, err)
}

// splitValues maps the window's values (one per field, in field order) back
// to the secret names and the sudo password.
func splitValues(ap Approval, values []string) (map[string]string, string, error) {
	var collected map[string]string
	for i, name := range ap.Secrets {
		if collected == nil {
			collected = map[string]string{}
		}
		collected[name] = values[i]
	}
	var sudo string
	if ap.Sudo {
		sudo = values[len(values)-1]
	}
	return collected, sudo, nil
}

// approvalPage builds the window data from the request: the reason, the
// adapter, the full command, nod's four facts in fixed order (always present)
// and one masked field per secret plus the sudo password. Pure: names only,
// never a value. The level band, cooldown, scroll gate and new-field marks
// are T8's; the zero values leave them off.
func approvalPage(ap Approval) window.Page {
	id := identity.Of(ap.Command, ap.Cwd, ap.Secrets, ap.Sudo || ap.Elevated)
	program := "no se puede determinar"
	if id.Determinable && len(id.Programs) > 0 {
		program = strings.Join(id.Programs, ", ")
	}
	folder := ap.Cwd
	switch {
	case folder == "":
		folder = "(el directorio de trabajo de nod)"
	case id.Folder != "" && id.Folder != folder:
		folder += " (repositorio: " + id.Folder + ")"
	}
	secrets := "ninguno"
	if len(ap.Secrets) > 0 {
		secrets = strings.Join(ap.Secrets, ", ")
	}
	root := "no"
	if ap.Sudo || ap.Elevated {
		root = "sí"
	}
	page := window.Page{
		AdapterName:    ap.Adapter.Name,
		AdapterVersion: ap.Adapter.Version,
		Reason:         ap.Reason,
		Command:        ap.Command,
		Facts: []window.Fact{
			{Label: factProgram, Value: program},
			{Label: factFolder, Value: folder},
			{Label: factSecrets, Value: secrets},
			{Label: factRoot, Value: root},
		},
	}
	for _, label := range ap.fields() {
		page.Fields = append(page.Fields, window.Field{Label: label})
	}
	return page
}
