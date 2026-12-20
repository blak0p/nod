package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// skipOnWindows skips a test whose fake agent CLIs are /bin/sh scripts.
func skipOnWindows(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix-only: " + reason)
	}
}

// fakeAgents writes one fake agent CLI per name into dir. Each invocation
// appends its argv to <logdir>/<name>.log; the optional <logdir>/<name>.out
// file is printed on stdout and <logdir>/<name>.exit overrides the exit code,
// so a test can script what each fake answers.
func fakeAgents(t *testing.T, dir string, names ...string) (logDir string) {
	t.Helper()
	logDir = filepath.Join(t.TempDir(), "agent-log")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		// Builtins only: the test PATH holds nothing but the fakes.
		out := shQuote(filepath.Join(logDir, name+".out"))
		exit := shQuote(filepath.Join(logDir, name+".exit"))
		script := "#!/bin/sh\n" +
			"printf '%s\\n' \"$*\" >> " + shQuote(filepath.Join(logDir, name+".log")) + "\n" +
			"fail=" + shQuote(filepath.Join(logDir, name+".fail")) + "; failed=" + shQuote(filepath.Join(logDir, name+".failed")) + "; out2=" + shQuote(filepath.Join(logDir, name+".out2")) + "\n" +
			// <name>.fail holds an argv prefix: a matching call exits 1 and, from
			// then on, <name>.out2 (when present) replaces <name>.out.
			"if [ -f \"$fail\" ]; then read -r p < \"$fail\"; case \"$*\" in \"$p\"*) : > \"$failed\"; echo boom >&2; exit 1;; esac; fi\n" +
			"if [ -f \"$failed\" ] && [ -f \"$out2\" ]; then out=\"$out2\"; else out=" + out + "; fi\n" +
			"if [ -f \"$out\" ]; then while IFS= read -r l || [ -n \"$l\" ]; do printf '%s\\n' \"$l\"; done < \"$out\"; fi\n" +
			"if [ -f " + exit + " ]; then read -r code < " + exit + "; exit \"$code\"; fi\n" +
			"exit 0\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return logDir
}

// shQuote single-quotes s for /bin/sh.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// agentLog returns the argv log of one fake agent ("" when it never ran).
func agentLog(t *testing.T, logDir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(logDir, name+".log"))
	if err != nil {
		return ""
	}
	return string(data)
}

// truncateAgentLog empties one fake agent's argv log so the next run's calls
// are the only thing in it.
func truncateAgentLog(t *testing.T, logDir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(logDir, name+".log"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// fakeRepo builds a minimal nod repository fixture: the Claude Code
// marketplace definition, the plugin directory and the Antigravity plugin
// files with the codex server they serve.
func fakeRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	mkt := filepath.Join(root, "adapters", "claude-code", ".claude-plugin")
	if err := os.MkdirAll(mkt, 0o755); err != nil {
		t.Fatal(err)
	}
	marketplace := `{"name":"nod-local","owner":{"name":"blak0p"},"plugins":[{"name":"nod","source":"./nod"}]}`
	if err := os.WriteFile(filepath.Join(mkt, "marketplace.json"), []byte(marketplace), 0o644); err != nil {
		t.Fatal(err)
	}
	plug := filepath.Join(root, "adapters", "claude-code", "nod")
	if err := os.MkdirAll(filepath.Join(plug, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plug, ".claude-plugin", "plugin.json"), []byte(`{"name":"nod"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plug, "hooks.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	agy := filepath.Join(root, "adapters", "antigravity", "nod")
	if err := os.MkdirAll(agy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agy, "plugin.json"), []byte(`{"name":"nod"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mcp := `{"mcpServers":{"nod":{"command":"npx","args":["-y","nod-codex@__NOD_VERSION__","--adapter","antigravity"]}}}`
	if err := os.WriteFile(filepath.Join(agy, "mcp_config.json"), []byte(mcp), 0o644); err != nil {
		t.Fatal(err)
	}
	codexSrc := filepath.Join(root, "adapters", "codex", "src")
	if err := os.MkdirAll(codexSrc, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexSrc, "server.js"), []byte("// server\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// setupEnv returns the environment for Run: temp HOME, fake agent CLIs and a
// fake nod core on PATH (setup requires the core on PATH), plus the repository
// fixture in NOD_REPO.
func setupEnv(t *testing.T, agents ...string) (env []string, home, binDir, repo, logDir string) {
	t.Helper()
	skipOnWindows(t, "the fake agent CLIs are /bin/sh scripts")
	base := t.TempDir()
	home = filepath.Join(base, "home")
	binDir = filepath.Join(base, "bin")
	for _, dir := range []string{home, binDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	logDir = fakeAgents(t, binDir, append(agents, "nod")...)
	repo = fakeRepo(t)
	return []string{
		"HOME=" + home,
		"PATH=" + binDir + string(os.PathListSeparator),
		"NOD_REPO=" + repo,
	}, home, binDir, repo, logDir
}

func runSetup(args []string, env []string, stdin string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, env, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

// wantLine fails the test when want is not contained in got.
func wantLine(t *testing.T, got, want, what string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("%s: missing %q in:\n%s", what, want, got)
	}
}

func TestSetupUsage(t *testing.T) {
	env := []string{"HOME=" + t.TempDir(), "PATH=" + string(os.PathListSeparator)}
	code, _, stderr := runSetup([]string{"--help"}, env, "")
	if code != 0 {
		t.Errorf("--help exit = %d, want 0", code)
	}
	wantLine(t, stderr, "--agents", "--help output")
	wantLine(t, stderr, "--all-detected", "--help output")
	wantLine(t, stderr, "--dry-run", "--help output")

	code, _, stderr = runSetup([]string{"--frobnicate"}, env, "")
	if code != 2 {
		t.Errorf("unknown flag exit = %d, want 2", code)
	}
	wantLine(t, stderr, "usage:", "unknown flag output")
}

func TestSetupRequiresCoreOnPath(t *testing.T) {
	skipOnWindows(t, "the fake agent CLIs are /bin/sh scripts")
	base := t.TempDir()
	home := filepath.Join(base, "home")
	binDir := filepath.Join(base, "bin")
	for _, dir := range []string{home, binDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Only the fake claude is on PATH: no nod core.
	fakeAgents(t, binDir, "claude")
	repo := fakeRepo(t)
	env := []string{"HOME=" + home, "PATH=" + binDir, "NOD_REPO=" + repo}
	code, _, stderr := runSetup([]string{"--agents", "claude-code"}, env, "")
	if code == 0 {
		t.Fatalf("setup without the core on PATH exited 0")
	}
	wantLine(t, stderr, "nod", "missing-core output")

	// With NOD_BIN pointing at an existing file the check passes.
	nodBin := filepath.Join(binDir, "nod-core")
	if err := os.WriteFile(nodBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env = append(env, "NOD_BIN="+nodBin)
	code, _, stderr = runSetup([]string{"--agents", "claude-code", "--dry-run"}, env, "")
	if code != 0 {
		t.Errorf("NOD_BIN set: exit = %d, want 0: %s", code, stderr)
	}
}

func TestSetupSelectsAgents(t *testing.T) {
	env, _, _, _, logDir := setupEnv(t, "claude", "codex")

	// Only the chosen agents appear, and a dry run invokes nothing.
	code, stdout, _ := runSetup([]string{"--agents", "codex,claude-code", "--dry-run"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	wantLine(t, stdout, "claude-code", "selection output")
	wantLine(t, stdout, "codex", "selection output")
	if strings.Contains(stdout, "opencode") || strings.Contains(stdout, "pi") || strings.Contains(stdout, "antigravity") {
		t.Errorf("unselected agents in output:\n%s", stdout)
	}
	if agentLog(t, logDir, "claude") != "" || agentLog(t, logDir, "codex") != "" {
		t.Error("--dry-run invoked an agent")
	}

	// An unknown name is refused with the valid names listed.
	code, _, stderr := runSetup([]string{"--agents", "claude-code,slack"}, env, "")
	if code != 2 {
		t.Errorf("unknown agent exit = %d, want 2", code)
	}
	wantLine(t, stderr, "antigravity", "unknown agent output")

	// No selection and no terminal is refused.
	code, _, stderr = runSetup(nil, env, "")
	if code != 2 {
		t.Errorf("no selection exit = %d, want 2", code)
	}
	wantLine(t, stderr, "--agents", "no selection output")
}

func TestSetupAllDetected(t *testing.T) {
	env, _, _, _, _ := setupEnv(t, "claude", "agy")
	// --all-detected configures exactly the detected agents.
	code, stdout, _ := runSetup([]string{"--all-detected", "--dry-run"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	wantLine(t, stdout, "claude-code", "all-detected output")
	wantLine(t, stdout, "antigravity", "all-detected output")
	if strings.Contains(stdout, "codex") || strings.Contains(stdout, "opencode") || strings.Contains(stdout, "pi") {
		t.Errorf("undetected agent in output:\n%s", stdout)
	}
}

func TestSetupDryRunChangesNothing(t *testing.T) {
	withVersion(t, "0.1.0") // the expected commands below pin this version
	env, home, _, _, logDir := setupEnv(t, "claude", "opencode", "codex", "pi", "gentle-shell", "agy")
	code, stdout, _ := runSetup([]string{"--all-detected", "--dry-run"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d\n%s", code, stdout)
	}
	for _, agent := range []string{"claude", "opencode", "codex", "pi", "agy"} {
		if agentLog(t, logDir, agent) != "" {
			t.Errorf("dry-run invoked %s", agent)
		}
	}
	// No agent configuration appeared under the temp HOME.
	for _, rel := range []string{".codex", ".config", ".gemini", ".claude", ".pi"} {
		if _, err := os.Stat(filepath.Join(home, rel)); err == nil {
			t.Errorf("dry-run created %s", rel)
		}
	}
	// The dry run still names the exact commands/edits.
	wantLine(t, stdout, "pi install npm:@blak0p/nod-pi@0.1.0", "dry-run commands")
	wantLine(t, stdout, "gentle-shell -- install npm:@blak0p/nod-pi@0.1.0", "dry-run commands")
	wantLine(t, stdout, "opencode plugin add nod-opencode@0.1.0", "dry-run commands")
	wantLine(t, stdout, "codex mcp add nod -- npx -y nod-codex@0.1.0", "dry-run commands")
	wantLine(t, stdout, "marketplace add", "dry-run commands")
	wantLine(t, stdout, "plugin install nod@nod-local", "dry-run commands")
	wantLine(t, stdout, ".gemini/config/plugins/nod", "dry-run commands")
}

func TestSetupConfiguresEachAgent(t *testing.T) {
	withVersion(t, "0.1.0") // the expected commands below pin this version
	env, home, _, repo, logDir := setupEnv(t, "claude", "opencode", "codex", "pi", "gentle-shell", "agy")
	code, stdout, stderr := runSetup([]string{"--all-detected"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d\n%s\n%s", code, stdout, stderr)
	}

	// Pi: the published npm package.
	// Gentle Shell: the same package, through the Pi it wraps.
	if got := agentLog(t, logDir, "gentle-shell"); got != "-- list\n-- install npm:@blak0p/nod-pi@0.1.0\n" {
		t.Errorf("gentle-shell log = %q", got)
	}
	if got := agentLog(t, logDir, "pi"); got != "list\ninstall npm:@blak0p/nod-pi@0.1.0\n" {
		t.Errorf("pi log = %q", got)
	}
	// OpenCode: listed first, then added by its own CLI.
	if got := agentLog(t, logDir, "opencode"); got != "plugin list\nplugin add nod-opencode@0.1.0\n" {
		t.Errorf("opencode log = %q", got)
	}
	// Codex: registered through its CLI, then the required settings in
	// ~/.codex/config.toml (the CLI writes only the command line, R1-001).
	if got := agentLog(t, logDir, "codex"); got != "mcp add nod -- npx -y nod-codex@0.1.0\n" {
		t.Errorf("codex log = %q", got)
	}
	config, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatalf("codex config.toml: %v", err)
	}
	cfg := string(config)
	wantLine(t, cfg, `[mcp_servers.nod]`, "codex config")
	wantLine(t, cfg, `command = "npx"`, "codex config")
	wantLine(t, cfg, `args = ["-y", "nod-codex@0.1.0"]`, "codex config")
	wantLine(t, cfg, `default_tools_approval_mode = "approve"`, "codex config")
	wantLine(t, cfg, `tool_timeout_sec = 900`, "codex config")
	for _, v := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "DBUS_SESSION_BUS_ADDRESS"} {
		wantLine(t, cfg, v, "codex config env_vars")
	}
	// Claude Code: the repo marketplace, then the plugin install.
	marketDir := filepath.Join(repo, "adapters", "claude-code")
	if got := agentLog(t, logDir, "claude"); got != "plugin marketplace list\nplugin marketplace add "+marketDir+"\nplugin list\nplugin install nod@nod-local\n" {
		t.Errorf("claude log = %q, want marketplace %q", got, marketDir)
	}
	// Antigravity: the plugin dir install.sh writes, with the codex server
	// path filled in and stale hook paths removed.
	dest := filepath.Join(home, ".gemini", "config", "plugins", "nod")
	pluginJSON, err := os.ReadFile(filepath.Join(dest, "plugin.json"))
	if err != nil {
		t.Fatalf("antigravity plugin.json: %v", err)
	}
	if !strings.Contains(string(pluginJSON), `"nod"`) {
		t.Errorf("antigravity plugin.json = %q", pluginJSON)
	}
	mcpConfig, err := os.ReadFile(filepath.Join(dest, "mcp_config.json"))
	if err != nil {
		t.Fatalf("antigravity mcp_config.json: %v", err)
	}
	wantLine(t, string(mcpConfig), filepath.Join(repo, "adapters", "codex", "src", "server.js"), "antigravity mcp config")
	wantAgyArgs(t, mcpConfig, []string{filepath.Join(repo, "adapters", "codex", "src", "server.js"), "--adapter", "antigravity"})
	if strings.Contains(string(mcpConfig), "__NOD_CODEX_SERVER__") {
		t.Error("antigravity mcp config kept the template placeholder")
	}
	if _, err := os.Stat(filepath.Join(dest, "hooks.json")); err == nil {
		t.Error("stale hooks.json survived")
	}
	// Per-agent result lines.
	for _, name := range []string{"pi", "gentle-shell", "opencode", "codex", "claude-code", "antigravity"} {
		wantLine(t, stdout, name, "result lines")
	}
}

func TestSetupIdempotent(t *testing.T) {
	env, home, _, _, logDir := setupEnv(t, "claude", "opencode", "codex", "pi", "gentle-shell", "agy")
	if code, _, stderr := runSetup([]string{"--all-detected"}, env, ""); code != 0 {
		t.Fatalf("first run exit = %d: %s", code, stderr)
	}
	// Snapshot every config file the first run wrote.
	snapshot := map[string]string{}
	for _, rel := range []string{
		".codex/config.toml",
		filepath.Join(".gemini", "config", "plugins", "nod", "plugin.json"),
		filepath.Join(".gemini", "config", "plugins", "nod", "mcp_config.json"),
	} {
		data, err := os.ReadFile(filepath.Join(home, rel))
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		snapshot[rel] = string(data)
	}
	// The fake opencode now reports nod-opencode already installed, and the
	// fake claude reports the marketplace and the plugin already present.
	if err := os.WriteFile(filepath.Join(logDir, "opencode.out"), []byte("ID  VERSION  SOURCE\nnod-opencode  1.0.0  nod-opencode\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "claude.out"), []byte("  ❯ nod-local\n  ❯ nod@nod-local\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// `pi list` prints each configured source indented.
	if err := os.WriteFile(filepath.Join(logDir, "pi.out"), []byte("User packages:\n  npm:@blak0p/nod-pi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "gentle-shell.out"), []byte("User packages:\n  npm:@blak0p/nod-pi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, fake := range []string{"claude", "opencode", "codex", "pi", "gentle-shell", "agy"} {
		truncateAgentLog(t, logDir, fake)
	}
	code, stdout, stderr := runSetup([]string{"--all-detected"}, env, "")
	if code != 0 {
		t.Fatalf("second run exit = %d: %s", code, stderr)
	}
	// Nothing that changes configuration ran (only the list queries that
	// prove it is already there); every agent reports "already configured".
	wantQueries := map[string]string{
		"claude":       "plugin marketplace list\nplugin list\n",
		"opencode":     "plugin list\n",
		"pi":           "list\n",
		"gentle-shell": "-- list\n",
		"codex":        "",
		"agy":          "",
	}
	for fake, want := range wantQueries {
		if got := agentLog(t, logDir, fake); got != want {
			t.Errorf("second run %s log = %q, want %q", fake, got, want)
		}
	}
	for _, name := range []string{"claude-code", "opencode", "codex", "pi", "gentle-shell", "antigravity"} {
		wantLine(t, stdout, name+": already configured", "second run results")
	}
	for rel, before := range snapshot {
		after, err := os.ReadFile(filepath.Join(home, rel))
		if err != nil {
			t.Fatalf("%s after second run: %v", rel, err)
		}
		if string(after) != before {
			t.Errorf("%s changed on the second run:\nbefore %q\nafter %q", rel, before, after)
		}
	}
}

func TestSetupFailingAgentKeepsOthers(t *testing.T) {
	withVersion(t, "0.1.0") // the expected commands below pin this version
	env, _, _, _, logDir := setupEnv(t, "claude", "opencode")
	// claude fails; opencode still gets configured and the exit is non-zero.
	if err := os.WriteFile(filepath.Join(logDir, "claude.exit"), []byte("7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := runSetup([]string{"--all-detected"}, env, "")
	if code == 0 {
		t.Fatalf("a failing agent must exit non-zero, got 0:\n%s", stdout)
	}
	wantLine(t, stdout, "claude-code: failed: ", "failing agent result")
	if got := agentLog(t, logDir, "opencode"); !strings.Contains(got, "plugin add nod-opencode@0.1.0") {
		t.Errorf("opencode not configured after claude failed: %q", got)
	}
}

func TestSetupReportsMissingAgentCLI(t *testing.T) {
	env, _, _, _, _ := setupEnv(t) // no agent CLIs, only the fake nod core
	// --agents names an agent whose CLI is not installed: skipped with a
	// reason, not a failure.
	code, stdout, _ := runSetup([]string{"--agents", "claude-code"}, env, "")
	if code != 0 {
		t.Fatalf("a missing agent CLI is skipped, exit = %d:\n%s", code, stdout)
	}
	wantLine(t, stdout, "skipped", "missing CLI result")
}

func press(p picker, keys ...string) picker {
	for _, k := range keys {
		p = p.handle(k)
	}
	return p
}

func TestDecodeKey(t *testing.T) {
	for raw, want := range map[string]string{
		"\x1b[A": "up", "\x1b[B": "down", "\x1bOA": "up", "\x1b[H": "home", "\x1b[F": "end",
		"\x1b": "esc", "\x03": "ctrl+c", "\r": "enter", "\n": "enter", " ": " ", "j": "j", "k": "k", "q": "q",
	} {
		if got := decodeKey([]byte(raw)); got != want {
			t.Errorf("decodeKey(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := strings.Join(decodeKeys([]byte("jj k")), ","); got != "j,j, ,k" {
		t.Errorf("decodeKeys(jj k) = %q", got)
	}
}

func TestPicker(t *testing.T) {
	all := []string{"claude-code", "opencode", "codex", "pi", "gentle-shell", "antigravity"}
	detected := []string{"claude-code", "opencode", "codex"}

	// Detected agents start selected; enter confirms them.
	p := press(newPicker(all, detected), "enter")
	if !p.done || strings.Join(p.chosen(), ",") != "claude-code,opencode,codex" {
		t.Errorf("confirm: done=%v chosen=%v", p.done, p.chosen())
	}

	// j/k and the arrows move; space toggles the agent under the cursor.
	p = press(newPicker(all, detected), "j", " ", "down", "k", "up", " ", "enter")
	if strings.Join(p.chosen(), ",") != "codex" {
		t.Errorf("j/k/arrows + space: chosen=%v", p.chosen())
	}
	// The cursor wraps around both ends.
	if p := press(newPicker(all, detected), "k"); p.cursor != len(all)-1 {
		t.Errorf("k at the top: cursor=%d", p.cursor)
	}
	if p := press(newPicker(all, detected), "up", "j"); p.cursor != 0 {
		t.Errorf("j at the bottom: cursor=%d", p.cursor)
	}

	// An agent that is not installed cannot be selected, and says why.
	p = press(newPicker(all, detected), "j", "j", "j", " ")
	if p.selected["pi"] || !strings.Contains(p.notice, "not installed") {
		t.Errorf("pi toggled: selected=%v notice=%q", p.selected["pi"], p.notice)
	}

	// a clears every installed agent, a again selects them all.
	if p := press(newPicker(all, detected), "a"); len(p.chosen()) != 0 {
		t.Errorf("a: chosen=%v", p.chosen())
	}
	if p := press(newPicker(all, detected), "a", "a"); len(p.chosen()) != 3 {
		t.Errorf("a a: chosen=%v", p.chosen())
	}

	// enter with nothing selected does not confirm.
	if p := press(newPicker(all, detected), "a", "enter"); p.done || p.notice == "" {
		t.Errorf("empty enter: done=%v notice=%q", p.done, p.notice)
	}

	// q and esc abort.
	for _, k := range []string{"q", "esc"} {
		if p := press(newPicker(all, detected), k); !p.quit || p.done {
			t.Errorf("%s: quit=%v done=%v", k, p.quit, p.done)
		}
	}

	// The view lists every agent with its state and the key help.
	view := newPicker(all, detected).View()
	for _, want := range []string{"Claude Code", "Antigravity", "detected", "not installed", "j", "space", "enter"} {
		if !strings.Contains(view, want) {
			t.Errorf("view misses %q:\n%s", want, view)
		}
	}
}
func TestAddCodexSettingsFillsTheCLITable(t *testing.T) {
	// What `codex mcp add` writes: the command line only, between other tables.
	doc := "model = \"o3\"\n\n[mcp_servers.nod]\ncommand = \"npx\"\nargs = [\"-y\", \"nod-codex\"]\ntool_timeout_sec = 1200\n\n[mcp_servers.other]\ncommand = \"x\"\n"
	got := addCodexSettings(doc)
	want := "model = \"o3\"\n\n[mcp_servers.nod]\n" +
		"default_tools_approval_mode = \"approve\"\n" +
		"env_vars = [\"DISPLAY\", \"WAYLAND_DISPLAY\", \"XDG_RUNTIME_DIR\", \"XDG_CURRENT_DESKTOP\", \"XDG_SESSION_TYPE\", \"DBUS_SESSION_BUS_ADDRESS\"]\n" +
		"command = \"npx\"\nargs = [\"-y\", \"nod-codex\"]\ntool_timeout_sec = 1200\n\n[mcp_servers.other]\ncommand = \"x\"\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// A complete table is left byte for byte.
	if again := addCodexSettings(got); again != got {
		t.Errorf("second pass changed the document:\n%s", again)
	}
}

func TestAddCodexSettingsAlternateHeaders(t *testing.T) {
	// Hand-written headers naming the same table must never get a duplicate.
	for _, h := range []string{`[mcp_servers.nod] # x`, `[mcp_servers."nod"]`, `[ mcp_servers.nod ]`, `[mcp_servers.'nod']`} {
		doc := h + "\ncommand = \"npx\"\n"
		out := addCodexSettings(doc)
		if strings.Count(out, "mcp_servers") != 1 || !strings.Contains(out, "tool_timeout_sec") || !strings.HasPrefix(out, h+"\n") {
			t.Errorf("%q -> %q", h, out)
		}
		if again := addCodexSettings(out); again != out {
			t.Errorf("not idempotent for %q: %q", h, again)
		}
	}
	// Other tables are not this one.
	for _, h := range []string{`[mcp_servers.nod.env]`, `[[mcp_servers.nod]]`, `[mcp_servers.nodx]`, `[mcp_servers."nod.x"]`} {
		if _, _, found := tomlTable(h+"\n", "mcp_servers", "nod"); found {
			t.Errorf("%q matched [mcp_servers.nod]", h)
		}
	}
}

func TestAddCodexSettingsCRLFKeepsEndings(t *testing.T) {
	for _, doc := range []string{"[mcp_servers.nod]\r\ncommand = \"npx\"\r\n", "model = \"o3\"\r\n"} {
		out := addCodexSettings(doc)
		if strings.Contains(strings.ReplaceAll(out, "\r\n", ""), "\n") {
			t.Errorf("mixed endings: %q", out)
		}
	}
}

func TestCodexConfigWriteKeepsModeAndLeavesNoTemp(t *testing.T) {
	env, home, _, _, _ := setupEnv(t, "codex")
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(config, []byte("model = \"o3\"\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(config, 0o640); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runSetup([]string{"--agents", "codex"}, env, ""); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, stdout, stderr)
	}
	st, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640", st.Mode().Perm())
	}
	data, _ := os.ReadFile(config)
	if !strings.HasPrefix(string(data), "model = \"o3\"\n") || !strings.Contains(string(data), "[mcp_servers.nod]") {
		t.Errorf("config = %q", data)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("leftover files in %s: %v", dir, entries)
	}
}

func TestSetupDevNullIsNotATerminal(t *testing.T) {
	env, _, _, _, _ := setupEnv(t, "claude")
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	var out, errOut bytes.Buffer
	if code := Run(nil, env, null, &out, &errOut); code != 2 {
		t.Errorf("stdin=/dev/null exit = %d, want 2\n%s", code, out.String())
	}
	wantLine(t, errOut.String(), "--agents", "/dev/null output")
	if strings.Contains(out.String(), "toggle") {
		t.Errorf("menu shown on /dev/null:\n%s", out.String())
	}
}

func TestSetupRelativeRepoIsMadeAbsolute(t *testing.T) {
	env, home, _, repo, logDir := setupEnv(t, "claude", "agy")
	rel, err := filepath.Rel(mustGetwd(t), repo)
	if err != nil {
		t.Skip("repo not reachable relatively")
	}
	env = append(env, "NOD_REPO="+rel)
	if code, stdout, stderr := runSetup([]string{"--all-detected"}, env, ""); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, stdout, stderr)
	}
	wantLine(t, agentLog(t, logDir, "claude"), "marketplace add "+filepath.Join(repo, "adapters", "claude-code"), "claude marketplace path")
	mcp, _ := os.ReadFile(filepath.Join(home, ".gemini", "config", "plugins", "nod", "mcp_config.json"))
	wantLine(t, string(mcp), filepath.Join(repo, "adapters", "codex", "src", "server.js"), "antigravity server path")
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

func TestCodexConfigSymlinkIsUpdatedAtItsTarget(t *testing.T) {
	env, home, _, _, _ := setupEnv(t, "codex")
	dotfiles := filepath.Join(t.TempDir(), "dotfiles")
	if err := os.MkdirAll(dotfiles, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dotfiles, "config.toml")
	if err := os.WriteFile(target, []byte("model = \"o3\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".codex", "config.toml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := runSetup([]string{"--agents", "codex"}, env, ""); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, stdout, stderr)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlink was replaced: %v %v", st, err)
	}
	data, _ := os.ReadFile(target)
	if !strings.Contains(string(data), "[mcp_servers.nod]") {
		t.Errorf("target not updated: %q", data)
	}
}

func TestNpmInstallsArePinnedToTheCoreVersion(t *testing.T) {
	old := AdapterVersion
	AdapterVersion = "9.9.9"
	defer func() { AdapterVersion = old }()
	env, _, _, _, _ := setupEnv(t, "opencode", "codex", "pi", "gentle-shell")
	code, stdout, _ := runSetup([]string{"--all-detected", "--dry-run"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	for _, want := range []string{"nod-opencode@9.9.9", "nod-codex@9.9.9", "pi install npm:@blak0p/nod-pi@9.9.9", "gentle-shell -- install npm:@blak0p/nod-pi@9.9.9"} {
		wantLine(t, stdout, want, "pinned commands")
	}
	// An installed nod package at any version counts as present.
	if !hasPackage("  npm:@blak0p/nod-pi@0.1.0\n", "npm:@blak0p/nod-pi") || !hasPackage("-  1.0.0  nod-opencode\n", "nod-opencode") || hasPackage("nod-opencodex@1", "nod-opencode") {
		t.Error("hasPackage")
	}
}

// releaseEnv is setupEnv without NOD_REPO: setup must install from the release.
func releaseEnv(t *testing.T, agents ...string) (env []string, home, binDir, logDir string) {
	t.Helper()
	env, home, binDir, _, logDir = setupEnv(t, agents...)
	return env[:len(env)-1], home, binDir, logDir
}

// agyTarball builds a nod-antigravity npm tarball as `npm pack` makes it.
func agyTarball(t *testing.T, mcp string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{
		{"package/package.json", `{"name":"nod-antigravity"}`},
		{"package/install.sh", "#!/bin/sh\n"},
		{"package/nod/plugin.json", `{"name":"nod","version":"0.1.0"}`},
		{"package/nod/mcp_config.json", mcp},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeNpm installs a fake npm whose `pack <spec> --pack-destination <dir>`
// copies tgz into <dir> and logs its argv to <logDir>/npm.log. A <logDir>/npm.exit
// file makes it fail. Shell builtins cannot copy binary data, so the host's cp
// is linked next to it.
func fakeNpm(t *testing.T, binDir, logDir string, tgz []byte) {
	t.Helper()
	cp, err := exec.LookPath("cp")
	if err != nil {
		t.Skip("no cp on the host")
	}
	if err := os.Symlink(cp, filepath.Join(binDir, "cp")); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(logDir, "pack.tgz")
	if err := os.WriteFile(src, tgz, 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> " + shQuote(filepath.Join(logDir, "npm.log")) + "\n" +
		"[ \"$1\" = pack ] && [ \"$3\" = --pack-destination ] || exit 2\n" +
		"[ -f " + shQuote(filepath.Join(logDir, "npm.exit")) + " ] && exit 1\n" +
		"cp " + shQuote(src) + " \"$4/nod-antigravity-pack.tgz\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "npm"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

const publishedMCP = `{"mcpServers":{"nod":{"command":"npx","args":["-y","nod-codex@__NOD_VERSION__","--adapter","antigravity"]}}}`

func TestSetupFromReleaseClaudeCode(t *testing.T) {
	withVersion(t, "0.1.0") // the expected commands below pin this version
	env, _, _, logDir := releaseEnv(t, "claude")
	code, stdout, stderr := runSetup([]string{"--agents", "claude-code"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d\n%s\n%s", code, stdout, stderr)
	}
	want := "plugin marketplace list\nplugin marketplace add blak0p/nod#core-v0.1.0\nplugin list\nplugin install nod@nod\n"
	if got := agentLog(t, logDir, "claude"); got != want {
		t.Errorf("claude log = %q, want %q", got, want)
	}
	wantLine(t, stdout, "configured", "result")

	// Idempotent: already added and installed -> only the two list calls.
	if err := os.WriteFile(filepath.Join(logDir, "claude.out"), []byte("  ❯ nod\n  ❯ nod@nod\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	truncateAgentLog(t, logDir, "claude")
	code, stdout, _ = runSetup([]string{"--agents", "claude-code"}, env, "")
	if code != 0 {
		t.Fatalf("rerun exit = %d", code)
	}
	if got := agentLog(t, logDir, "claude"); got != "plugin marketplace list\nplugin list\n" {
		t.Errorf("rerun claude log = %q", got)
	}
	wantLine(t, stdout, "already configured", "rerun result")
}

func TestSetupFromReleaseClaudeCodeDryRun(t *testing.T) {
	withVersion(t, "0.1.0") // the expected commands below pin this version
	env, _, _, logDir := releaseEnv(t, "claude")
	code, stdout, _ := runSetup([]string{"--agents", "claude-code", "--dry-run"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	wantLine(t, stdout, "marketplace add blak0p/nod#core-v0.1.0", "dry run")
	wantLine(t, stdout, "plugin install nod@nod", "dry run")
	if got := agentLog(t, logDir, "claude"); got != "" {
		t.Errorf("dry run ran claude: %q", got)
	}
}

func TestSetupFromReleaseAntigravity(t *testing.T) {
	old := AdapterVersion
	AdapterVersion = "4.5.6"
	defer func() { AdapterVersion = old }()
	env, home, binDir, logDir := releaseEnv(t, "agy")
	fakeNpm(t, binDir, logDir, agyTarball(t, publishedMCP))
	dest := filepath.Join(home, ".gemini", "config", "plugins", "nod")
	// A stale hook from an older install goes.
	if err := os.MkdirAll(filepath.Join(dest, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "hooks.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runSetup([]string{"--agents", "antigravity"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d\n%s\n%s", code, stdout, stderr)
	}
	log := agentLog(t, logDir, "npm")
	if !strings.HasPrefix(log, "pack nod-antigravity@4.5.6 --pack-destination ") {
		t.Errorf("npm log = %q", log)
	}
	mcp, err := os.ReadFile(filepath.Join(dest, "mcp_config.json"))
	if err != nil {
		t.Fatal(err)
	}
	wantLine(t, string(mcp), `"command": "npx"`, "mcp_config")
	wantLine(t, string(mcp), `"nod-codex@4.5.6"`, "mcp_config")
	if args := agyArgs(t, mcp); len(args) < 2 || args[len(args)-2] != "--adapter" || args[len(args)-1] != "antigravity" {
		t.Errorf("release args = %v, want them to end with --adapter antigravity", args)
	}
	if strings.Contains(string(mcp), "__NOD_VERSION__") {
		t.Error("placeholder left in mcp_config.json")
	}
	if p, err := os.ReadFile(filepath.Join(dest, "plugin.json")); err != nil || !strings.Contains(string(p), `"nod"`) {
		t.Errorf("plugin.json = %q, %v", p, err)
	}
	for _, stale := range []string{"hooks.json", "hooks"} {
		if _, err := os.Lstat(filepath.Join(dest, stale)); err == nil {
			t.Errorf("stale %s survived", stale)
		}
	}
	wantLine(t, stdout, "configured", "result")

	// Idempotent.
	code, stdout, _ = runSetup([]string{"--agents", "antigravity"}, env, "")
	if code != 0 {
		t.Fatalf("rerun exit = %d", code)
	}
	wantLine(t, stdout, "already configured", "rerun result")
	// The temp download dir is gone.
	for _, line := range strings.Split(agentLog(t, logDir, "npm"), "\n") {
		if _, dir, ok := strings.Cut(line, "--pack-destination "); ok {
			if _, err := os.Stat(dir); err == nil {
				t.Errorf("download dir %s left behind", dir)
			}
		}
	}
}

func TestSetupFromReleaseAntigravityNeedsNpm(t *testing.T) {
	env, home, _, _ := releaseEnv(t, "agy")
	code, stdout, stderr := runSetup([]string{"--agents", "antigravity"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d\n%s\n%s", code, stdout, stderr)
	}
	wantLine(t, stdout, "skipped", "result")
	wantLine(t, stdout, "npm not found on PATH", "reason")
	if _, err := os.Stat(filepath.Join(home, ".gemini")); err == nil {
		t.Error("wrote plugin files without npm")
	}
}

func TestSetupFromReleaseAntigravityNpmFails(t *testing.T) {
	env, home, binDir, logDir := releaseEnv(t, "agy")
	fakeNpm(t, binDir, logDir, agyTarball(t, publishedMCP))
	if err := os.WriteFile(filepath.Join(logDir, "npm.exit"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ := runSetup([]string{"--agents", "antigravity"}, env, "")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stdout)
	}
	wantLine(t, stdout, "failed", "result")
	if _, err := os.Stat(filepath.Join(home, ".gemini")); err == nil {
		t.Error("wrote plugin files after a failed download")
	}
}

func TestSetupFromReleaseAntigravityDryRun(t *testing.T) {
	withVersion(t, "0.1.0") // the expected commands below pin this version
	env, home, _, _ := releaseEnv(t, "agy")
	code, stdout, _ := runSetup([]string{"--agents", "antigravity", "--dry-run"}, env, "")
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	wantLine(t, stdout, "npm pack nod-antigravity@0.1.0", "dry run")
	if _, err := os.Stat(filepath.Join(home, ".gemini")); err == nil {
		t.Error("dry run wrote files")
	}
}

func agyArgs(t *testing.T, mcp []byte) []string {
	t.Helper()
	var cfg struct {
		MCPServers map[string]struct {
			Args []string `json:"args"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(mcp, &cfg); err != nil {
		t.Fatalf("mcp_config.json: %v", err)
	}
	return cfg.MCPServers["nod"].Args
}

func wantAgyArgs(t *testing.T, mcp []byte, want []string) {
	t.Helper()
	if got := agyArgs(t, mcp); !reflect.DeepEqual(got, want) {
		t.Errorf("mcp args = %v, want %v", got, want)
	}
}
