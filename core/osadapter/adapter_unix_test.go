//go:build !windows

package osadapter

import (
	"context"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// S1/S2: each unix platform gets its own adapter, which reports its platform.
func TestAdapterForUnixPlatforms(t *testing.T) {
	for _, p := range []Platform{PlatformLinux, PlatformDarwin, PlatformWSL} {
		a := AdapterFor(p)
		if a.Platform() != p {
			t.Errorf("AdapterFor(%q).Platform() = %q, want %q", p, a.Platform(), p)
		}
	}
}

// S2: unix commands run through /bin/sh, unchanged.
func TestUnixShellArgv(t *testing.T) {
	argv, err := AdapterFor(PlatformLinux).ShellArgv("echo hi")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"/bin/sh", "-c", "echo hi"}; !reflect.DeepEqual(argv, want) {
		t.Fatalf("ShellArgv = %q, want %q", argv, want)
	}
}

// S2: a cancelled command is killed as a whole process tree (own process
// group, group kill).
func TestUnixConfigureProcessKillsWholeTree(t *testing.T) {
	cmd := exec.Command("true")
	if err := AdapterFor(PlatformLinux).ConfigureProcess(cmd); err != nil {
		t.Fatal(err)
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		t.Fatalf("command must run in its own process group, attr: %+v", cmd.SysProcAttr)
	}
	if cmd.Cancel == nil {
		t.Fatal("cancel must kill the whole process tree")
	}
}

// S1: the windows platform has no adapter on unix builds; every operation
// fails with the clear not-supported error instead.
func TestWindowsPlatformIsNotSupportedOnUnixBuilds(t *testing.T) {
	a := AdapterFor(PlatformWindows)
	want := "nod: Windows is not supported yet"
	if _, err := a.ShellArgv("echo hi"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("ShellArgv error = %v, want it to say %q", err, want)
	}
	if _, _, err := a.PrepareSudo(context.Background(), "pw"); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("PrepareSudo error = %v, want it to say %q", err, want)
	}
	if _, err := a.PromptCandidates(func(string) string { return "" }); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("PromptCandidates error = %v, want it to say %q", err, want)
	}
	if err := a.ConfigureProcess(exec.Command("true")); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("ConfigureProcess error = %v, want it to say %q", err, want)
	}
}

// S7/S12: the default prompt program chain, pinned by platform, so the tests
// pass on any host. (Moved from core/prompt with the code.)
func TestDefaultCandidates(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cases := []struct {
		name     string
		platform Platform
		env      map[string]string
		want     []string
	}{
		{"darwin", PlatformDarwin, map[string]string{"DISPLAY": ":0"}, []string{"osascript"}},
		{"kde", PlatformLinux, map[string]string{"WAYLAND_DISPLAY": "w", "XDG_CURRENT_DESKTOP": "KDE"}, []string{"pinentry", "kdialog", "zenity", "systemd-ask-password"}},
		{"gnome x11", PlatformLinux, map[string]string{"DISPLAY": ":0", "XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}, []string{"pinentry", "zenity", "kdialog", "systemd-ask-password"}},
		{"headless", PlatformLinux, map[string]string{}, []string{"zenity", "kdialog", "systemd-ask-password"}},
		{"wsl runs the linux chain", PlatformWSL, map[string]string{"DISPLAY": ":0", "XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}, []string{"pinentry", "zenity", "kdialog", "systemd-ask-password"}},
	}
	for _, c := range cases {
		if got := defaultCandidates(c.platform, env(c.env)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: candidates = %v, want %v", c.name, got, c.want)
		}
	}
}
