package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withVersion sets AdapterVersion for one test.
func withVersion(t *testing.T, v string) {
	t.Helper()
	old := AdapterVersion
	AdapterVersion = v
	t.Cleanup(func() { AdapterVersion = old })
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSetupRefusesInvalidAdapterVersion(t *testing.T) {
	for _, v := range []string{"", "1.2", "01.2.3", "1.02.3", "1.2.3-rc.1", "v1.2.3", "1.2.3+b", "1.2.x"} {
		for _, args := range [][]string{
			{"--agents", "claude-code"}, {"--all-detected"}, {"--upgrade"}, {"--agents", "codex", "--dry-run"},
		} {
			withVersion(t, v)
			env, _, _, _, logDir := setupEnv(t, "claude", "codex")
			code, stdout, stderr := runSetup(args, env, "")
			if code != 1 {
				t.Errorf("version %q %v: exit = %d, want 1", v, args, code)
			}
			wantLine(t, stderr, "nod setup: invalid adapter version "+`"`+v+`"`+" (want X.Y.Z, e.g. 1.2.3)", "stderr")
			if stdout != "" || agentLog(t, logDir, "claude") != "" || agentLog(t, logDir, "codex") != "" {
				t.Errorf("version %q %v touched something: stdout %q", v, args, stdout)
			}
		}
	}
	withVersion(t, "10.20.30")
	env, _, _, _, _ := setupEnv(t, "claude")
	if code, _, stderr := runSetup([]string{"--agents", "claude-code", "--dry-run"}, env, ""); code != 0 {
		t.Errorf("valid version rejected: %d %s", code, stderr)
	}
}

func TestSetupUsageDocumentsUpgrade(t *testing.T) {
	_, _, stderr := runSetup([]string{"--help"}, []string{"PATH="}, "")
	wantLine(t, stderr, "--upgrade", "help")
	wantLine(t, stderr, "non-interactive", "help")
}

func TestClaudeMarketplaceDetectionIsExact(t *testing.T) {
	withVersion(t, "0.1.0") // the expected commands below pin this version
	env, _, _, logDir := releaseEnv(t, "claude")
	// "nod" only appears inside another marketplace's description.
	writeFile(t, filepath.Join(logDir, "claude.out"), "  ❯ other\n    Source: nod\n")
	code, _, stderr := runSetup([]string{"--agents", "claude-code"}, env, "")
	if code != 0 {
		t.Fatalf("exit %d %s", code, stderr)
	}
	wantLine(t, agentLog(t, logDir, "claude"), "plugin marketplace add blak0p/nod#core-v0.1.0", "claude log")
}

func claudeUpgradeOut(logDir, body string) {
	_ = os.WriteFile(filepath.Join(logDir, "claude.out"), []byte(body), 0o644)
}

func TestUpgradeClaudeCode(t *testing.T) {
	withVersion(t, "9.9.9")
	env, _, _, logDir := releaseEnv(t, "claude")

	// Configured at an older tag: marketplace is re-added at the new tag.
	claudeUpgradeOut(logDir, "  ❯ nod@nod\n[{\"name\":\"nod\",\"source\":\"github\",\"repo\":\"blak0p/nod\",\"ref\":\"core-v0.1.0\"}]\n")
	code, stdout, stderr := runSetup([]string{"--upgrade"}, env, "")
	if code != 0 {
		t.Fatalf("exit %d %s", code, stderr)
	}
	want := "plugin list\nplugin marketplace list --json\nplugin marketplace remove nod\nplugin marketplace add blak0p/nod#core-v9.9.9\nplugin list\n"
	if got := agentLog(t, logDir, "claude"); got != want {
		t.Errorf("claude log = %q, want %q", got, want)
	}
	if stdout != "claude-code: configured\n" {
		t.Errorf("stdout = %q", stdout)
	}

	// Already at the pin (9.9.9 must not match 9.9.90): no change.
	truncateAgentLog(t, logDir, "claude")
	claudeUpgradeOut(logDir, "  ❯ nod@nod\n[{\"name\":\"nod\",\"source\":\"github\",\"repo\":\"blak0p/nod\",\"ref\":\"core-v9.9.9\"}]\n")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if got := agentLog(t, logDir, "claude"); code != 0 || got != "plugin list\nplugin marketplace list --json\n" || stdout != "claude-code: already configured\n" {
		t.Errorf("pinned: code %d log %q stdout %q", code, got, stdout)
	}
	truncateAgentLog(t, logDir, "claude")
	claudeUpgradeOut(logDir, "  ❯ nod@nod\n[{\"name\":\"nod\",\"source\":\"github\",\"repo\":\"blak0p/nod\",\"ref\":\"core-v9.9.90\"}]\n")
	runSetup([]string{"--upgrade"}, env, "")
	wantLine(t, agentLog(t, logDir, "claude"), "marketplace add blak0p/nod#core-v9.9.9\n", "9.9.90 is not 9.9.9")

	// Same tag from another repository is not nod's pin.
	truncateAgentLog(t, logDir, "claude")
	claudeUpgradeOut(logDir, "  ❯ nod@nod\n[{\"name\":\"nod\",\"source\":\"github\",\"repo\":\"someone/else\",\"ref\":\"core-v9.9.9\"}]\n")
	runSetup([]string{"--upgrade"}, env, "")
	wantLine(t, agentLog(t, logDir, "claude"), "marketplace add blak0p/nod#core-v9.9.9\n", "other repo is not the pin")

	// Unparseable marketplace list: the agent fails, nothing is removed.
	truncateAgentLog(t, logDir, "claude")
	claudeUpgradeOut(logDir, "  ❯ nod@nod\nnot json\n")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if got := agentLog(t, logDir, "claude"); code != 1 || got != "plugin list\nplugin marketplace list --json\n" || !strings.HasPrefix(stdout, "claude-code: failed: claude plugin marketplace list --json: ") {
		t.Errorf("bad json: code %d log %q stdout %q", code, got, stdout)
	}

	// Installed without nod: left alone.
	truncateAgentLog(t, logDir, "claude")
	claudeUpgradeOut(logDir, "  ❯ other@other\n[]\n")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if got := agentLog(t, logDir, "claude"); code != 0 || got != "plugin list\nplugin marketplace list --json\n" || stdout != "claude-code: skipped (nod not configured)\n" {
		t.Errorf("unconfigured: code %d log %q stdout %q", code, got, stdout)
	}
}

const codexTable = "[mcp_servers.nod]\ncommand = \"npx\"\nargs = [\"-y\", \"%s\"]\ntool_timeout_sec = 900\n"

func TestUpgradeCodexRewritesArgs(t *testing.T) {
	withVersion(t, "2.0.0")
	cases := map[string]string{"unpinned": "nod-codex", "old": "nod-codex@1.0.0"}
	for name, spec := range cases {
		for _, nl := range []string{"\n", "\r\n"} {
			env, home, _, _, logDir := setupEnv(t, "codex", "claude")
			cfg := filepath.Join(home, ".codex", "config.toml")
			mk := func(s string) string {
				return strings.ReplaceAll("model = \"x\"\n\n"+strings.Replace(codexTable, "%s", s, 1)+"\n[other]\nargs = [\"-y\", \"nod-codex\"]\n", "\n", nl)
			}
			writeFile(t, cfg, mk(spec))
			code, stdout, stderr := runSetup([]string{"--upgrade"}, env, "")
			if code != 0 || stdout != "claude-code: skipped (nod not configured)\ncodex: configured\n" {
				t.Fatalf("%s: code %d stdout %q stderr %q", name, code, stdout, stderr)
			}
			if got := readFile(t, cfg); got != mk("nod-codex@2.0.0") {
				t.Errorf("%s crlf=%v config = %q", name, nl == "\r\n", got)
			}
			if agentLog(t, logDir, "codex") != "" {
				t.Errorf("codex CLI ran")
			}
			// Second run: pinned already, byte-identical, "already configured".
			before := readFile(t, cfg)
			_, stdout, _ = runSetup([]string{"--upgrade", "--agents", "codex"}, env, "")
			if stdout != "codex: already configured\n" || readFile(t, cfg) != before {
				t.Errorf("rerun: %q", stdout)
			}
		}
	}
}

func TestUpgradeCodexWithoutNodIsLeftAlone(t *testing.T) {
	withVersion(t, "2.0.0")
	env, home, _, _, _ := setupEnv(t, "codex")
	cfg := filepath.Join(home, ".codex", "config.toml")
	writeFile(t, cfg, "[mcp_servers.other]\nargs = [\"-y\", \"nod-codex\"]\n")
	code, stdout, _ := runSetup([]string{"--upgrade"}, env, "")
	if code != 0 || stdout != "codex: skipped (nod not configured)\n" || readFile(t, cfg) != "[mcp_servers.other]\nargs = [\"-y\", \"nod-codex\"]\n" {
		t.Errorf("code %d stdout %q", code, stdout)
	}
	// No config file at all.
	env, home, _, _, _ = setupEnv(t, "codex")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if _, err := os.Stat(filepath.Join(home, ".codex")); code != 0 || stdout != "codex: skipped (nod not configured)\n" || err == nil {
		t.Errorf("no config: code %d stdout %q", code, stdout)
	}
}

func TestUpgradePackageAgents(t *testing.T) {
	withVersion(t, "2.0.0")
	env, _, _, _, logDir := setupEnv(t, "opencode", "pi", "gentle-shell")
	writeFile(t, filepath.Join(logDir, "opencode.out"), "ID  VERSION  SOURCE\nnod-opencode  1.0.0  nod-opencode\n")
	writeFile(t, filepath.Join(logDir, "pi.out"), "User packages:\n  npm:@blak0p/nod-pi@1.0.0\n")
	// gentle-shell has no nod: left alone.
	writeFile(t, filepath.Join(logDir, "gentle-shell.out"), "User packages:\n  npm:other\n")
	code, stdout, stderr := runSetup([]string{"--upgrade"}, env, "")
	if code != 0 {
		t.Fatalf("exit %d %s", code, stderr)
	}
	if stdout != "opencode: configured\npi: configured\ngentle-shell: skipped (nod not configured)\n" {
		t.Errorf("stdout = %q", stdout)
	}
	for fake, want := range map[string]string{
		"opencode":     "plugin list\nplugin add nod-opencode@2.0.0\n",
		"pi":           "list\ninstall npm:@blak0p/nod-pi@2.0.0\n",
		"gentle-shell": "-- list\n",
	} {
		if got := agentLog(t, logDir, fake); got != want {
			t.Errorf("%s log = %q, want %q", fake, got, want)
		}
	}

	// Already at the pin: queries only.
	writeFile(t, filepath.Join(logDir, "opencode.out"), "nod-opencode  2.0.0  nod-opencode\n")
	writeFile(t, filepath.Join(logDir, "pi.out"), "  npm:@blak0p/nod-pi@2.0.0\n")
	truncateAgentLog(t, logDir, "opencode")
	truncateAgentLog(t, logDir, "pi")
	code, stdout, _ = runSetup([]string{"--upgrade", "--agents", "opencode,pi"}, env, "")
	if code != 0 || stdout != "opencode: already configured\npi: already configured\n" ||
		agentLog(t, logDir, "opencode") != "plugin list\n" || agentLog(t, logDir, "pi") != "list\n" {
		t.Errorf("pinned: %d %q", code, stdout)
	}
}

func TestUpgradeFailureExitsNonZeroAndContinues(t *testing.T) {
	withVersion(t, "2.0.0")
	env, home, _, _, logDir := setupEnv(t, "opencode", "codex")
	writeFile(t, filepath.Join(logDir, "opencode.out"), "nod-opencode  1.0.0\n")
	writeFile(t, filepath.Join(logDir, "opencode.exit"), "3\n")
	cfg := filepath.Join(home, ".codex", "config.toml")
	writeFile(t, cfg, strings.Replace(codexTable, "%s", "nod-codex", 1))
	code, stdout, _ := runSetup([]string{"--upgrade"}, env, "")
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	wantLine(t, stdout, "opencode: failed: opencode plugin list:", "failure line")
	wantLine(t, stdout, "codex: configured\n", "other agent continues")
	wantLine(t, readFile(t, cfg), "nod-codex@2.0.0", "codex pinned")
}

func TestUpgradeAntigravity(t *testing.T) {
	withVersion(t, "2.0.0")
	env, home, binDir, logDir := releaseEnv(t, "agy")
	fakeNpm(t, binDir, logDir, agyTarball(t, publishedMCP))
	plugins := filepath.Join(home, ".gemini", "config", "plugins", "nod")

	// Not installed: nothing downloaded, nothing written.
	code, stdout, _ := runSetup([]string{"--upgrade"}, env, "")
	if _, err := os.Stat(plugins); code != 0 || stdout != "antigravity: skipped (nod not configured)\n" || err == nil || agentLog(t, logDir, "npm") != "" {
		t.Errorf("unconfigured: %d %q", code, stdout)
	}

	writeFile(t, filepath.Join(plugins, "plugin.json"), `{"name":"nod","version":"1.0.0"}`)
	writeFile(t, filepath.Join(plugins, "mcp_config.json"), strings.ReplaceAll(publishedMCP, "__NOD_VERSION__", "1.0.0"))
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if code != 0 || stdout != "antigravity: configured\n" {
		t.Fatalf("upgrade: %d %q", code, stdout)
	}
	wantLine(t, readFile(t, filepath.Join(plugins, "mcp_config.json")), "nod-codex@2.0.0", "mcp pinned")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if code != 0 || stdout != "antigravity: already configured\n" {
		t.Errorf("rerun: %d %q", code, stdout)
	}
}

func TestUpgradeSkipsUndetectedAndHonoursAgentsList(t *testing.T) {
	withVersion(t, "2.0.0")
	env, home, _, _, logDir := setupEnv(t, "codex", "opencode")
	cfg := filepath.Join(home, ".codex", "config.toml")
	body := strings.Replace(codexTable, "%s", "nod-codex", 1)
	writeFile(t, cfg, body)
	writeFile(t, filepath.Join(logDir, "opencode.out"), "nod-opencode  1.0.0\n")
	// Only opencode named; codex untouched. pi is not installed and named: skipped.
	code, stdout, _ := runSetup([]string{"--upgrade", "--agents", "opencode,pi"}, env, "")
	if code != 0 || stdout != "opencode: configured\npi: skipped (pi not found on PATH)\n" || readFile(t, cfg) != body {
		t.Errorf("%d %q", code, stdout)
	}
	// --all-detected is the same as the default and never starts a picker.
	code, stdout, _ = runSetup([]string{"--upgrade", "--all-detected"}, env, "")
	if code != 0 {
		t.Errorf("all-detected: %d", code)
	}
	wantLine(t, stdout, "codex: configured", "all-detected")
}

func TestUpgradeDryRunChangesNothing(t *testing.T) {
	withVersion(t, "2.0.0")
	env, home, _, _, logDir := setupEnv(t, "codex", "opencode")
	cfg := filepath.Join(home, ".codex", "config.toml")
	body := strings.Replace(codexTable, "%s", "nod-codex", 1)
	writeFile(t, cfg, body)
	writeFile(t, filepath.Join(logDir, "opencode.out"), "nod-opencode  1.0.0\n")
	code, stdout, _ := runSetup([]string{"--upgrade", "--dry-run"}, env, "")
	if code != 0 || readFile(t, cfg) != body || agentLog(t, logDir, "opencode") != "plugin list\n" {
		t.Errorf("%d log %q", code, agentLog(t, logDir, "opencode"))
	}
	wantLine(t, stdout, "opencode: would run: opencode plugin add nod-opencode@2.0.0", "plan")
	wantLine(t, stdout, "codex: would pin", "plan")
}

// opencode's real list prints the version before the name
// ("ID  VERSION  SOURCE" / "-  1.0.0  nod-opencode").
func TestUpgradeReadsOpencodeColumns(t *testing.T) {
	withVersion(t, "2.0.0")
	env, _, _, _, logDir := setupEnv(t, "opencode")
	writeFile(t, filepath.Join(logDir, "opencode.out"), "ID  VERSION  SOURCE\n-   1.3.0    other-plugin\n-   2.0.0    nod-opencode\n")
	code, stdout, _ := runSetup([]string{"--upgrade"}, env, "")
	if code != 0 || stdout != "opencode: already configured\n" || agentLog(t, logDir, "opencode") != "plugin list\n" {
		t.Errorf("current: code %d stdout %q log %q", code, stdout, agentLog(t, logDir, "opencode"))
	}
	truncateAgentLog(t, logDir, "opencode")
	writeFile(t, filepath.Join(logDir, "opencode.out"), "ID  VERSION  SOURCE\n-   2.0.0    other-plugin\n-   1.0.0    nod-opencode\n")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if code != 0 || stdout != "opencode: configured\n" || agentLog(t, logDir, "opencode") != "plugin list\nplugin add nod-opencode@2.0.0\n" {
		t.Errorf("older: code %d stdout %q log %q", code, stdout, agentLog(t, logDir, "opencode"))
	}
}

func TestUpgradeClaudeCodeAddFailureKeepsNod(t *testing.T) {
	withVersion(t, "9.9.9")
	for _, c := range []struct{ entry, previous string }{
		{`{"name":"nod","repo":"blak0p/nod","ref":"core-v0.1.0"}`, "blak0p/nod#core-v0.1.0"},
		{`{"name":"nod","repo":"blak0p/nod"}`, "blak0p/nod"},
	} {
		env, _, _, logDir := releaseEnv(t, "claude")
		claudeUpgradeOut(logDir, "  ❯ nod@nod\n["+c.entry+"]\n")
		writeFile(t, filepath.Join(logDir, "claude.out2"), "  ❯ other@other\n")
		writeFile(t, filepath.Join(logDir, "claude.fail"), "plugin marketplace add blak0p/nod#core-v9.9.9\n")
		code, stdout, _ := runSetup([]string{"--upgrade"}, env, "")
		want := "plugin list\nplugin marketplace list --json\nplugin marketplace remove nod\n" +
			"plugin marketplace add blak0p/nod#core-v9.9.9\nplugin marketplace add " + c.previous + "\nplugin list\nplugin install nod@nod\n"
		if got := agentLog(t, logDir, "claude"); got != want {
			t.Errorf("log = %q, want %q", got, want)
		}
		if code != 1 || !strings.HasPrefix(stdout, "claude-code: failed: ") {
			t.Errorf("code %d stdout %q", code, stdout)
		}
	}
}

func TestUpgradeClaudeCodeRepairsMissingPlugin(t *testing.T) {
	withVersion(t, "9.9.9")
	env, _, _, logDir := releaseEnv(t, "claude")
	claudeUpgradeOut(logDir, "  ❯ other@other\n[{\"name\":\"nod\",\"repo\":\"blak0p/nod\",\"ref\":\"core-v0.1.0\"}]\n")
	code, stdout, _ := runSetup([]string{"--upgrade"}, env, "")
	want := "plugin list\nplugin marketplace list --json\nplugin marketplace remove nod\n" +
		"plugin marketplace add blak0p/nod#core-v9.9.9\nplugin list\nplugin install nod@nod\n"
	if got := agentLog(t, logDir, "claude"); code != 0 || got != want || stdout != "claude-code: configured\n" {
		t.Errorf("stale pin: code %d log %q stdout %q", code, got, stdout)
	}

	truncateAgentLog(t, logDir, "claude")
	claudeUpgradeOut(logDir, "  ❯ other@other\n[{\"name\":\"nod\",\"repo\":\"blak0p/nod\",\"ref\":\"core-v9.9.9\"}]\n")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	want = "plugin list\nplugin marketplace list --json\nplugin list\nplugin install nod@nod\n"
	if got := agentLog(t, logDir, "claude"); code != 0 || got != want || stdout != "claude-code: configured\n" {
		t.Errorf("at pin: code %d log %q stdout %q", code, got, stdout)
	}

	truncateAgentLog(t, logDir, "claude")
	claudeUpgradeOut(logDir, "  ❯ other@other\n[{\"name\":\"nod\",\"repo\":\"someone/else\"}]\n")
	code, stdout, _ = runSetup([]string{"--upgrade"}, env, "")
	if got := agentLog(t, logDir, "claude"); code != 0 || got != "plugin list\nplugin marketplace list --json\n" || stdout != "claude-code: skipped (nod not configured)\n" {
		t.Errorf("foreign: code %d log %q stdout %q", code, got, stdout)
	}
}

func TestHasMarketplaceRealOutput(t *testing.T) {
	out := "Configured marketplaces:\n\n  ❯ claude-plugins-official\n    Source: GitHub (anthropics/claude-plugins-official)\n\n  ❯ nod-local\n    Source: Folder (/x)\n"
	if !hasMarketplace(out, "nod-local") || hasMarketplace(out, "nod") {
		t.Error("hasMarketplace on real CLI output")
	}
}
