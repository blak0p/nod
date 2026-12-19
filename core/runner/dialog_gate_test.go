package runner

import (
	"os"
	"path/filepath"
	"testing"

	"nod/core/protocol"
)

// Approval gate: the command never runs unless the window returns an
// approval with exactly one non-empty value per field — a denial, a failure,
// a wrong value count or an empty value all leave the marker file the
// command would create absent and OK false.
func TestRunWindowGate(t *testing.T) {
	cases := []struct {
		name string
		opts fakeWindowOpts
	}{
		{"denied", fakeWindowOpts{deny: true}},
		{"fewer-values", fakeWindowOpts{values: []string{"only-one"}}},
		{"more-values", fakeWindowOpts{values: []string{"a", "b", "c"}}},
		{"empty-values", fakeWindowOpts{values: []string{"", ""}}},
		{"one-empty-value", fakeWindowOpts{values: []string{"a", ""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setFakeWindow(t, tc.opts)
			marker := filepath.Join(t.TempDir(), "ran")
			res := run(t, protocol.Request{
				Command: "touch " + shellQuote(marker),
				Secrets: []string{"TOKEN"},
				Sudo:    true,
			})
			if res.OK {
				t.Fatalf("unexpected OK response: %+v", res)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("command ran despite the window failure")
			}
		})
	}
}
