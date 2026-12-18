package prompt

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"nod/core/identity"
	"nod/core/measure"
	"nod/core/repeat"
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

// openRepeatStore opens the user's repeat store. A variable so tests point it
// at a temp dir; any error makes the call heavy, never a failed approval.
var openRepeatStore = func() (*repeat.Store, error) {
	dir, err := repeat.DefaultDir()
	if err != nil {
		return nil, err
	}
	ttl := repeat.DefaultTTL
	if cfg, err := repeat.ConfigDir(); err == nil {
		ttl = repeat.TTLFromConfig(cfg)
	}
	return repeat.Open(dir, time.Now, ttl)
}

// recordApprovalTime stores how long the human took to approve (S10). A
// variable so tests replace it. The default ignores every error, so
// measuring never fails an approval (it is one small append, synchronous).
// Inside a test binary it writes nothing: tests approve through fake windows
// and must never skew the developer's real approvals file.
var recordApprovalTime = func(level string, d time.Duration) {
	if testing.Testing() {
		return
	}
	dir, err := measure.Dir()
	if err != nil {
		return
	}
	_ = measure.Record(dir, time.Now(), level, d)
}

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
	id := identity.Of(ap.Command, ap.Cwd, ap.Secrets, ap.Sudo || ap.Elevated)
	store, storeErr := openRepeatStore()
	var look repeat.Result
	if storeErr == nil && store != nil {
		look = store.Lookup(id)
	} else {
		store = nil
		look = repeat.Result{NewFields: fieldNames(id)}
	}
	page := approvalPage(ap, look)
	started := time.Now()
	res, err := window.Open(ctx, page)
	elapsed := time.Since(started)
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
	recordApprovalTime(page.Level, elapsed)
	if store != nil {
		_ = store.Record(id) // a write failure never fails the approval
	}
	return splitValues(ap, res.Values)
}

// fieldNames lists every identity field name: with no store nothing was
// seen, so everything is new.
func fieldNames(id identity.Identity) []string {
	var out []string
	for _, f := range id.Fields() {
		out = append(out, f.Name)
	}
	return out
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

// approvalPage builds the window data from the request and the repeat
// lookup: the level band (repeated: medium, 1 s; otherwise heavy, 3 s), the
// reason, the adapter, the full command, nod's four facts in fixed order
// (always present, the new ones marked) and one masked field per secret plus
// the sudo password. Pure: names only, never a value.
func approvalPage(ap Approval, look repeat.Result) window.Page {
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
		RequireScroll:  true,
		Facts: []window.Fact{
			{Label: factProgram, Value: program},
			{Label: factFolder, Value: folder},
			{Label: factSecrets, Value: secrets},
			{Label: factRoot, Value: root},
		},
	}
	switch {
	case look.Repeated:
		page.Level, page.LevelLabel, page.CooldownMS = "medium", "REPETIDO", 1000
	case len(look.NewFields) == 0:
		page.Level, page.LevelLabel, page.CooldownMS = "heavy", "NUEVO · combinación nueva", 3000
	default:
		page.Level, page.LevelLabel, page.CooldownMS = "heavy", "NUEVO", 3000
		isNew := map[string]bool{}
		for _, n := range look.NewFields {
			isNew[n] = true
		}
		page.Facts[0].New = isNew["programs"]
		page.Facts[1].New = isNew["folder"]
		page.Facts[2].New = isNew["secrets"] && len(ap.Secrets) > 0
		page.Facts[3].New = isNew["secrets"] && (ap.Sudo || ap.Elevated)
	}
	for _, label := range ap.fields() {
		page.Fields = append(page.Fields, window.Field{Label: label})
	}
	return page
}
