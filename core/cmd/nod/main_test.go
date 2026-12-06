package main

import (
	"encoding/json"
	"os"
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

	t.Run("exec sudo uses askpass once and redacts the password", func(t *testing.T) {
		fakeDir := t.TempDir()
		log := filepath.Join(fakeDir, "calls")
		// Fake sudo: requires -A, asks $SUDO_ASKPASS like the real one,
		// re-prompts once on a wrong password, then runs the command.
		script := `#!/bin/sh
echo "$*" >> "` + log + `"
[ "$1" = "-A" ] || { echo "sudo: a terminal is required" >&2; exit 1; }
shift
for try in 1 2; do
  pw=$("$SUDO_ASKPASS" "[sudo] password:") || { echo "sudo: no password was provided" >&2; exit 1; }
  if [ "$pw" = "right-pass" ]; then exec "$@"; fi
  echo "Sorry, try again. got $pw" >&2
done
exit 1
`
		if err := os.WriteFile(filepath.Join(fakeDir, "sudo"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		runSudo := func(password string) protocol.Response {
			cmd := exec.Command(bin, "exec")
			cmd.Env = append(os.Environ(), "PATH="+fakeDir+":"+os.Getenv("PATH"))
			req, _ := json.Marshal(protocol.Request{Version: 1, Command: "sudo echo root-ok; echo $SUDO_ASKPASS_PW_LEAK", SudoPassword: password})
			cmd.Stdin = strings.NewReader(string(req))
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(out), password) {
				t.Fatalf("password leaked: %s", out)
			}
			var res protocol.Response
			if err := json.Unmarshal(out, &res); err != nil {
				t.Fatal(err)
			}
			return res
		}

		ok := runSudo("right-pass")
		if !ok.OK || ok.Output != "root-ok\n\n" {
			t.Fatalf("right password: %+v", ok)
		}
		bad := runSudo("wrong-pass")
		if bad.Output != "Sorry, try again. got [REDACTED]\nnod askpass: password already used or unavailable\nsudo: no password was provided\n\n" {
			t.Fatalf("wrong password: %+v", bad)
		}
		calls, _ := os.ReadFile(log)
		if string(calls) != "-A echo root-ok\n-A echo root-ok\n" {
			t.Fatalf("sudo calls = %q", calls)
		}
	})

	t.Run("exec without sudo password leaves sudo untouched", func(t *testing.T) {
		cmd := exec.Command(bin, "exec")
		cmd.Stdin = strings.NewReader(`{"version":1,"command":"echo \"[$SUDO_ASKPASS]\""}`)
		cmd.Env = append(os.Environ(), "SUDO_ASKPASS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		_ = json.Unmarshal(out, &res)
		if !res.OK || res.Output != "[]\n" {
			t.Fatalf("unexpected: %s", out)
		}
	})

	t.Run("askpass without a reachable socket fails", func(t *testing.T) {
		out, err := exec.Command(bin, "askpass", filepath.Join(t.TempDir(), "missing.sock")).CombinedOutput()
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 1 || !strings.HasPrefix(string(out), "nod askpass: ") {
			t.Fatalf("err=%v out=%q", err, out)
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
