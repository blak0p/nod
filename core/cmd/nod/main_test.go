package main

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"nod/core/protocol"
)

func buildNod(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "nod")
	out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build failed: %v\n%s", err, out)
	}
	return bin
}

func TestCLI(t *testing.T) {
	bin := buildNod(t)

	t.Run("version", func(t *testing.T) {
		out, err := exec.Command(bin, "version").Output()
		if err != nil {
			t.Fatal(err)
		}
		var v struct {
			Protocol int    `json:"protocol"`
			Nod      string `json:"nod"`
		}
		if err := json.Unmarshal(out, &v); err != nil || v.Protocol != protocol.Version || v.Nod == "" {
			t.Fatalf("version output %q (%v)", out, err)
		}
	})

	t.Run("exec redacts secrets", func(t *testing.T) {
		cmd := exec.Command(bin, "exec")
		cmd.Stdin = strings.NewReader(`{"version":1,"command":"echo $TOKEN","secrets":{"TOKEN":"abc-999"}}`)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("bad json %q: %v", out, err)
		}
		if !res.OK || res.Output != "[REDACTED]\n" || strings.Contains(string(out), "abc-999") {
			t.Fatalf("unexpected: %s", out)
		}
	})

	t.Run("exec malformed json", func(t *testing.T) {
		cmd := exec.Command(bin, "exec")
		cmd.Stdin = strings.NewReader(`{not json`)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("bad json %q: %v", out, err)
		}
		if res.OK || res.ExitCode != -1 || !strings.HasPrefix(res.Error, "invalid request:") {
			t.Fatalf("unexpected: %s", out)
		}
	})

	t.Run("unknown command", func(t *testing.T) {
		cmd := exec.Command(bin, "frobnicate")
		out, err := cmd.CombinedOutput()
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 2 || !strings.Contains(string(out), "usage: nod <version|exec>") {
			t.Fatalf("err=%v out=%q", err, out)
		}
	})
}
