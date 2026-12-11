package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nod/core/protocol"
)

// Dialog gate (the verifier's runner regression case): the command never
// runs unless the dialog returns exactly one non-empty value per field — a
// crash, a failure, a wrong value count or an empty value all leave the
// marker file the command would create absent and OK false.
func TestRunDialogGate(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		code   int
	}{
		{"exit-139", nil, 139},
		{"exit-2", nil, 2},
		{"fewer-values", []string{"only-one"}, 0},
		{"more-values", []string{"a", "b", "c"}, 0},
		{"value-with-tab", []string{"a\tb", "c"}, 0}, // 3 parts for 2 fields
		{"empty-values", []string{"", ""}, 0},
		{"no-output", nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skipOnWindows(t, "the fake dialog program is a /bin/sh script")
			log := filepath.Join(t.TempDir(), "dialog.log")
			installApprovalZenity(t, log, tc.values, tc.code)
			marker := filepath.Join(t.TempDir(), "ran")

			res := run(t, protocol.Request{
				Command:             "touch " + marker,
				CollectSecrets:      []string{"TOKEN"},
				CollectSudoPassword: true,
			})
			if res.OK {
				t.Fatalf("unexpected OK response: %+v", res)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatal("command ran despite the dialog failure")
			}
		})
	}
}

// Pi-style no dialog (S3): a request carrying its values in secrets /
// sudo_password and no collect fields opens no dialog at all — the fake
// dialog is installed but never runs, and the log stays absent.
func TestRunPiStyleNoDialog(t *testing.T) {
	skipOnWindows(t, "the fake dialog program is a /bin/sh script")
	log := filepath.Join(t.TempDir(), "dialog.log")
	installApprovalZenity(t, log, []string{"never-asked"}, 0)

	res := run(t, protocol.Request{
		Command: `echo "using $API_TOKEN"`,
		Secrets: map[string]string{"API_TOKEN": "adapter-tok"},
	})
	if !res.OK || res.Output != "using [REDACTED]\n" {
		t.Fatalf("unexpected response: %+v", res)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("a dialog opened for a Pi-style request")
	}
	if strings.Contains(res.Output, "adapter-tok") {
		t.Fatal("the value leaked")
	}
}
