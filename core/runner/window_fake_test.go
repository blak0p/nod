package runner

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"nod/core/window"
)

// fakeWindowOpts configures the fake approval window: no test opens a real
// one. By default it approves with "v" in every field.
type fakeWindowOpts struct {
	value  string   // approve with this value in every field
	values []string // approve with exactly these values (wins over value)
	deny   bool     // Deny / Esc / closed window
	err    error    // the window fails to open
	delay  time.Duration
}

// windowRecorder records what the fake window was asked to show.
type windowRecorder struct {
	mu    sync.Mutex
	pages []window.Page
}

func (r *windowRecorder) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pages)
}

func (r *windowRecorder) last(t *testing.T) window.Page {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pages) == 0 {
		t.Fatal("the approval window was never opened")
	}
	return r.pages[len(r.pages)-1]
}

// setFakeWindow replaces the window opener for one test.
func setFakeWindow(t *testing.T, o fakeWindowOpts) *windowRecorder {
	t.Helper()
	rec := &windowRecorder{}
	old := window.Open
	window.Open = func(ctx context.Context, p window.Page) (window.Result, error) {
		rec.mu.Lock()
		rec.pages = append(rec.pages, p)
		rec.mu.Unlock()
		if o.delay > 0 {
			select {
			case <-time.After(o.delay):
			case <-ctx.Done():
				return window.Result{}, ctx.Err()
			}
		}
		switch {
		case o.err != nil:
			return window.Result{}, o.err
		case o.deny:
			return window.Result{}, nil
		case o.values != nil:
			return window.Result{Approved: true, Values: o.values}, nil
		}
		v := o.value
		if v == "" {
			v = "v"
		}
		values := make([]string, len(p.Fields))
		for i := range values {
			values[i] = v
		}
		return window.Result{Approved: true, Values: values}, nil
	}
	t.Cleanup(func() { window.Open = old })
	return rec
}

// shellQuote single-quotes s for /bin/sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
