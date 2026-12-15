package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"nod/core/osadapter"
	"nod/core/protocol"
)

// S4/R3-002: cancellation is reported only when it actually interrupted the
// command. Race: the command finishes successfully and the context is
// cancelled around that finish — the result must stay the normal one, not
// "command cancelled".
//
// The race is pinned deterministically: the command touches a marker and
// then exits; the fake adapter cancels the context the moment the marker
// appears, which is strictly after the command started and before Run
// inspects the context. The fake adapter sets no cmd.Cancel, so the cancel
// never kills the process (exec's watcher only kills via Cancel or the
// WaitDelay overrun, and the command finishes first): the command's own
// success is the only outcome, and the runner must not rewrite it as a
// cancellation.
func TestRunCancelAroundFinishedCommandReportsNormalResult(t *testing.T) {
	skipOnWindows(t, "the fake adapter runs commands through /bin/sh")
	marker := filepath.Join(t.TempDir(), "up")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	t.Cleanup(osadapter.SetAdapter(raceAdapter{marker: marker, cancel: cancel}))
	res := Run(ctx, protocol.Request{
		Version: protocol.Version, Command: "touch " + shellQuote(marker) + "; sleep 0.2",
		Adapter: protocol.Adapter{Name: "test-adapter", Version: "0.0.0"},
		Reason:  "test reason", Cwd: t.TempDir(),
	})
	if !res.OK || res.ExitCode != 0 || res.Error != "" {
		t.Fatalf("a command that finished on its own must report its normal result, got: %+v", res)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("command never ran: %v", err)
	}
}

// raceAdapter runs the command through /bin/sh and cancels the test's
// context as soon as the command's marker file appears: the cancel lands
// while the command is still winding down and before Run checks the
// context. It deliberately installs no cmd.Cancel, so nothing kills the
// process — the cancel can only reach the runner's post-run logic.
type raceAdapter struct {
	marker string
	cancel context.CancelFunc
}

func (raceAdapter) Platform() osadapter.Platform { return osadapter.PlatformLinux }

func (a raceAdapter) ShellArgv(command string) ([]string, error) {
	return []string{"/bin/sh", "-c", command}, nil
}

func (a raceAdapter) ConfigureProcess(cmd *exec.Cmd) (func() error, error) {
	// CommandContext installs a default Cancel that kills the process;
	// clearing it lets the command run to its own finish after the cancel
	// (exec's documented seam), so the only outcome is the command's own.
	cmd.Cancel = nil
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(a.marker); err == nil {
				a.cancel()
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	return nil, nil
}

func (raceAdapter) Elevate(_ context.Context, _ bool, argv []string, _ string) ([]string, func(), []string, error) {
	return argv, func() {}, nil, nil
}

func (raceAdapter) CollectsSudoPassword() bool { return false }

func (raceAdapter) PromptCandidates(func(string) string) ([]string, error) {
	return nil, nil
}

func (raceAdapter) PromptArgv(string, string, string, func(string) string) ([]string, []string, bool) {
	return nil, nil, false
}
