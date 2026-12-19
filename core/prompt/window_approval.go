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
// lookup: the level (repeated: medium, 1 s; otherwise heavy, 3 s), the agent
// name, the reason, the full command, the context chips that apply (the
// folder always, one per secret, root for sudo; a chip whose fact is new is
// marked) and one masked field per secret plus the sudo password. Pure:
// names only, never a value.
func approvalPage(ap Approval, look repeat.Result) window.Page {
	id := identity.Of(ap.Command, ap.Cwd, ap.Secrets, ap.Sudo || ap.Elevated)
	folder := ap.Cwd
	switch {
	case folder == "":
		folder = "(nod's working directory)"
	case id.Folder != "" && id.Folder != folder:
		folder += " (repository: " + id.Folder + ")"
	}
	page := window.Page{
		AgentName:     ap.Adapter.Name,
		Reason:        ap.Reason,
		Command:       ap.Command,
		RequireScroll: true,
	}
	isNew := map[string]bool{}
	switch {
	case look.Repeated:
		page.Level, page.CooldownMS = "medium", 1000
	default:
		page.Level, page.CooldownMS = "heavy", 3000
		for _, n := range look.NewFields {
			isNew[n] = true
		}
	}
	page.Chips = append(page.Chips, window.Chip{Verb: "in", Value: folder, New: isNew["folder"]})
	for _, name := range ap.Secrets {
		page.Chips = append(page.Chips, window.Chip{Verb: "uses", Value: name, New: isNew["secrets"]})
	}
	if ap.Sudo || ap.Elevated {
		page.Chips = append(page.Chips, window.Chip{Verb: "as", Value: "root", New: isNew["secrets"]})
	}
	for _, label := range ap.fields() {
		page.Fields = append(page.Fields, window.Field{Label: label})
	}
	return page
}
