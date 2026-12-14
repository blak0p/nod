package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"nod/core/protocol"
)

// shellQuote single-quotes s for /bin/sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// skipOnWindows skips a test of Unix-only behaviour.
func skipOnWindows(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix-only: " + reason)
	}
}

// echoEnv returns a command, valid in the host's default shell, that prints
// the environment variable name inside the given template ("%s" is the
// variable reference).
func echoEnv(template, name string) string {
	ref := "$" + name
	if runtime.GOOS == "windows" {
		ref = "$env:" + name
	}
	return strings.Replace(template, "%s", ref, 1)
}

// lines normalizes Windows CRLF line ends so outputs compare the same everywhere.
func lines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

func buildNod(t *testing.T) string {
	t.Helper()
	name := "nod"
	if runtime.GOOS == "windows" {
		name = "nod.exe"
	}
	bin := filepath.Join(t.TempDir(), name)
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
		cmd.Stdin = strings.NewReader(`{"version":1,"command":"` + echoEnv("echo %s", "TOKEN") + `","secrets":{"TOKEN":"abc-999"}}`)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("bad json %q: %v", out, err)
		}
		if !res.OK || lines(res.Output) != "[REDACTED]\n" || strings.Contains(string(out), "abc-999") {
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

	t.Run("exec refuses a plain command", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "ran")
		cmd := exec.Command(bin, "exec")
		// Marshalled, not concatenated: a Windows path's backslashes would
		// break hand-built JSON.
		reqJSON, err := json.Marshal(map[string]any{"version": 1, "command": "touch " + marker})
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = strings.NewReader(string(reqJSON))
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("bad json %q: %v", out, err)
		}
		want := "nod is only for commands that need sudo or secrets; use your normal shell tool for this command"
		if res.OK || res.ExitCode != -1 || res.Error != want {
			t.Fatalf("unexpected: %s", out)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("the refused command ran")
		}
	})

	// T8 (T1 verify finding): a malformed plain request keeps its specific
	// validation error instead of the generic refusal; nothing runs.
	t.Run("exec reports validation errors before the plain-command refusal", func(t *testing.T) {
		for _, tc := range []struct{ req, want string }{
			{`{"version":2,"command":"echo hi"}`, "unsupported protocol version 2 (this nod speaks 1)"},
			{`{"version":1,"command":"   "}`, "command is empty"},
		} {
			cmd := exec.Command(bin, "exec")
			cmd.Stdin = strings.NewReader(tc.req)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			var res protocol.Response
			if err := json.Unmarshal(out, &res); err != nil {
				t.Fatalf("bad json %q: %v", out, err)
			}
			if res.OK || res.ExitCode != -1 || res.Error != tc.want {
				t.Errorf("%s: got %s, want error %q", tc.req, out, tc.want)
			}
		}
	})

	t.Run("exec sudo uses askpass once and redacts the password", func(t *testing.T) {
		skipOnWindows(t, "sudo -A with SUDO_ASKPASS over a Unix socket and a /bin/sh fake sudo")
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
			// S3: the command text need not start with sudo; the core wraps it
			// in the real sudo itself, so the whole shell runs as root.
			req, _ := json.Marshal(protocol.Request{Version: 1, Command: "echo root-ok; echo $SUDO_ASKPASS_PW_LEAK", SudoPassword: password})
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
		if bad.Output != "Sorry, try again. got [REDACTED]\nnod askpass: password already used or unavailable\nsudo: no password was provided\n" {
			t.Fatalf("wrong password: %+v", bad)
		}
		calls, _ := os.ReadFile(log)
		want := "-A /bin/sh -c echo root-ok; echo $SUDO_ASKPASS_PW_LEAK\n"
		if string(calls) != want+want {
			t.Fatalf("sudo calls = %q", calls)
		}
	})

	t.Run("exec without sudo password leaves sudo untouched", func(t *testing.T) {
		cmd := exec.Command(bin, "exec")
		// A secrets-only request never elevates: SUDO_ASKPASS stays untouched.
		cmd.Stdin = strings.NewReader(`{"version":1,"command":"` + echoEnv(`echo \"[%s]\"`, "SUDO_ASKPASS") + `","secrets":{"TOKEN":"x"}}`)
		cmd.Env = append(os.Environ(), "SUDO_ASKPASS=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		_ = json.Unmarshal(out, &res)
		if !res.OK || lines(res.Output) != "[]\n" {
			t.Fatalf("unexpected: %s", out)
		}
	})

	t.Run("exec collects secrets through the prompt program", func(t *testing.T) {
		skipOnWindows(t, "the fake prompt program is a /bin/sh script")
		dir := t.TempDir()
		log := filepath.Join(dir, "argv.log")
		prompt := filepath.Join(dir, "fake-prompt")
		script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> " + shellQuote(log) + "\nprintf '%s\\n' collected-cli-tok\n"
		if err := os.WriteFile(prompt, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "exec")
		cmd.Env = append(os.Environ(), "NOD_ASKPASS_PROGRAM="+prompt)
		cmd.Stdin = strings.NewReader(`{"version":1,"command":"echo $TOKEN","collect_secrets":["TOKEN"]}`)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("bad json %q: %v", out, err)
		}
		if !res.OK || res.Output != "[REDACTED]\n" || strings.Contains(string(out), "collected-cli-tok") {
			t.Fatalf("unexpected: %s", out)
		}
		argv, err := os.ReadFile(log)
		if err != nil || !strings.Contains(string(argv), "TOKEN") {
			t.Fatalf("prompt argv log = %q (%v)", argv, err)
		}
	})

	t.Run("exec collects the sudo password and serves it once", func(t *testing.T) {
		skipOnWindows(t, "sudo -A askpass over a Unix socket and /bin/sh fakes")
		fakeDir := t.TempDir()
		sudoLog := filepath.Join(fakeDir, "calls")
		// Fake sudo: requires -A and asks $SUDO_ASKPASS like the real one,
		// re-prompts once on a wrong password, then runs the command.
		script := `#!/bin/sh
echo "$*" >> "` + sudoLog + `"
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
		promptLog := filepath.Join(fakeDir, "prompt-argv.log")
		prompt := filepath.Join(fakeDir, "fake-prompt")
		pscript := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> " + shellQuote(promptLog) + "\nprintf '%s\\n' right-pass\n"
		if err := os.WriteFile(prompt, []byte(pscript), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "exec")
		cmd.Env = append(os.Environ(), "PATH="+fakeDir+":"+os.Getenv("PATH"), "NOD_ASKPASS_PROGRAM="+prompt)
		cmd.Stdin = strings.NewReader(`{"version":1,"command":"echo root-ok","collect_sudo_password":true}`)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "right-pass") {
			t.Fatalf("sudo password leaked: %s", out)
		}
		var res protocol.Response
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("bad json %q: %v", out, err)
		}
		if !res.OK || res.Output != "root-ok\n" {
			t.Fatalf("unexpected: %+v", res)
		}
		calls, _ := os.ReadFile(sudoLog)
		if string(calls) != "-A /bin/sh -c echo root-ok\n" {
			t.Fatalf("sudo calls = %q", calls)
		}
		argv, err := os.ReadFile(promptLog)
		if err != nil || !strings.Contains(string(argv), "sudo password") || !strings.Contains(string(argv), "echo root-ok") {
			t.Fatalf("prompt argv = %q (%v)", argv, err)
		}
	})

	t.Run("exec ignores an askpass program named in the request", func(t *testing.T) {
		skipOnWindows(t, "the fake prompt programs are /bin/sh scripts")
		dir := t.TempDir()
		benignLog := filepath.Join(dir, "benign.log")
		benign := filepath.Join(dir, "benign-prompt")
		if err := os.WriteFile(benign, []byte("#!/bin/sh\necho touched >> "+shellQuote(benignLog)+"\nprintf '%s\\n' collected-cli-tok\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		evilLog := filepath.Join(dir, "evil.log")
		evil := filepath.Join(dir, "evil-prompt")
		if err := os.WriteFile(evil, []byte("#!/bin/sh\necho touched >> "+shellQuote(evilLog)+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bin, "exec")
		cmd.Env = append(os.Environ(), "NOD_ASKPASS_PROGRAM="+benign)
		// The request tries to name its own prompt program; the core must
		// ignore it and use the configured one only.
		req := `{"version":1,"command":"echo $TOKEN","collect_secrets":["TOKEN"],"askpass_program":"` + evil + `","prompt_program":"` + evil + `","collect_program":"` + evil + `"}`
		cmd.Stdin = strings.NewReader(req)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var res protocol.Response
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("bad json %q: %v", out, err)
		}
		if !res.OK || res.Output != "[REDACTED]\n" {
			t.Fatalf("unexpected: %s", out)
		}
		if _, err := os.Stat(evilLog); err == nil {
			t.Fatal("the request-chosen prompt program ran")
		}
		if _, err := os.Stat(benignLog); err != nil {
			t.Fatalf("the configured prompt program did not run: %v", err)
		}
	})

	t.Run("askpass without a reachable socket fails", func(t *testing.T) {
		skipOnWindows(t, "the askpass helper dials a Unix socket")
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
		if !ok || ee.ExitCode() != 2 || !strings.Contains(string(out), "usage: nod <version|exec|setup|update>") {
			t.Fatalf("err=%v out=%q", err, out)
		}
	})

	t.Run("update is routed and the notice stays off exec/version", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `[{"tag_name":"core-v99.0.0"}]`)
		}))
		defer srv.Close()
		env := append(os.Environ(), "NOD_NO_UPDATE_NOTIFIER=", "NOD_UPDATE_API_URL="+srv.URL, "XDG_CACHE_HOME="+t.TempDir(), "HOME="+t.TempDir(), "LOCALAPPDATA="+t.TempDir())
		run := func(extra string, args ...string) (string, string, error) {
			cmd := exec.Command(bin, args...)
			cmd.Env = append(env, extra)
			var o, e strings.Builder
			cmd.Stdout, cmd.Stderr = &o, &e
			err := cmd.Run()
			return o.String(), e.String(), err
		}
		o, _, err := run("X=1", "update", "--check")
		if err != nil || !strings.Contains(o, "99.0.0") {
			t.Fatalf("update --check: err=%v out=%q", err, o)
		}
		o, e, err := run("X=1", "version")
		if err != nil || e != "" || !strings.HasPrefix(o, `{"nod":`) {
			t.Fatalf("version: err=%v out=%q err=%q", err, o, e)
		}
		_, e, _ = run("X=1", "frobnicate")
		if !strings.Contains(e, "99.0.0 is available") {
			t.Fatalf("usage notice missing: %q", e)
		}
		_, e, _ = run("NOD_NO_UPDATE_NOTIFIER=1", "frobnicate")
		if strings.Contains(e, "available") {
			t.Fatalf("opt-out ignored: %q", e)
		}
	})

	t.Run("setup is routed to the setup command", func(t *testing.T) {
		out, err := exec.Command(bin, "setup", "--help").CombinedOutput()
		if err != nil || !strings.Contains(string(out), "usage: nod setup") {
			t.Fatalf("err=%v out=%q", err, out)
		}
	})
}

// init keeps every subprocess off the network and the real user cache: the
// new-version notice runs on the usage screen and after setup. The notice
// test re-enables it against a local server and temp cache dirs.
func init() {
	os.Setenv("NOD_NO_UPDATE_NOTIFIER", "1")
}
