// Package setup implements `nod setup`: it detects which agents are installed,
// lets the user choose which ones to configure, and installs the nod adapter
// for each one with that agent's own install mechanism. Re-running it is safe:
// every step first checks whether nod is already there.
package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// cliTimeout bounds one agent CLI call so a CLI waiting on the network or a
// login can never hang setup.
const cliTimeout = 5 * time.Minute

// Usage is the help text of `nod setup`.
const Usage = "usage: nod setup [--agents a,b | --all-detected] [--dry-run]\n" +
	"       nod setup --upgrade [--agents a,b] [--dry-run]\n" +
	"  --agents a,b    configure these agents: claude-code, opencode, codex, pi, gentle-shell, antigravity\n" +
	"  --all-detected  configure every agent whose CLI is on PATH\n" +
	"  --dry-run       print what would run or change, change nothing\n" +
	"  --upgrade       non-interactive (no picker, no prompt): re-pin nod to this version in every\n" +
	"                  agent that already has it; agents without nod are left alone. With --agents,\n" +
	"                  only those; --all-detected is the default. Exits 1 if any agent failed.\n" +
	"Without --agents or --all-detected, setup opens a picker (needs a terminal):\n" +
	"  up/k down/j move, space toggle, a all, enter install, q quit.\n" +
	"Claude Code and Antigravity install from the release (pinned to this nod's version);\n" +
	"set NOD_REPO to a nod checkout to install them from it instead (development).\n"

// AdapterVersion is the adapter release setup installs. Core and adapters are
// released together under one version, so main sets it to the core's own
// version; every npm install is pinned to it, never "latest" (a hijacked or
// compromised publish must not reach users on their next start).
var AdapterVersion = "0.2.0"

// pkg returns name pinned to AdapterVersion ("nod-codex@0.1.0").
func pkg(name string) string { return name + "@" + AdapterVersion }

// semverRe is a release version as release.yml accepts it: X.Y.Z, no
// prerelease, no build metadata, no leading zeros.
var semverRe = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// errNotConfigured marks an agent where --upgrade finds no nod to upgrade.
var errNotConfigured = errSkipped{"nod not configured"}

// agent is one supported agent: its setup name and the CLI that proves it is installed.
type agent struct {
	name string
	cli  string
}

// agents lists every supported agent in the order setup reports them.
var agents = []agent{
	{"claude-code", "claude"},
	{"opencode", "opencode"},
	{"codex", "codex"},
	{"pi", "pi"},
	{"gentle-shell", "gentle-shell"},
	{"antigravity", "agy"},
}

// codexSettings are the keys [mcp_servers.nod] needs beyond the command line
// `codex mcp add` writes (R1-001), in the order setup writes them.
var codexSettings = []struct{ name, value string }{
	{"default_tools_approval_mode", `"approve"`},
	{"tool_timeout_sec", "900"},
	{"env_vars", `["DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "DBUS_SESSION_BUS_ADDRESS"]`},
}

// errSkipped marks an agent setup leaves alone, with the reason.
type errSkipped struct{ reason string }

func (e errSkipped) Error() string { return e.reason }

// env is the environment setup runs with (never the process's own, so tests
// can isolate HOME and PATH).
type env struct {
	vars   []string
	dryRun bool
	styled bool // icons, colour and spinners after the interactive picker
	out    io.Writer
}

func (e env) get(key string) string {
	for i := len(e.vars) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(e.vars[i], "="); ok && k == key {
			return v
		}
	}
	return ""
}

// lookPath finds name on this environment's PATH.
func (e env) lookPath(name string) (string, bool) {
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{".exe", ".cmd", ".bat", ""}
	}
	for _, dir := range filepath.SplitList(e.get("PATH")) {
		if dir == "" {
			continue
		}
		for _, ext := range exts {
			p := filepath.Join(dir, name+ext)
			if st, err := os.Stat(p); err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0o111 != 0) {
				return p, true
			}
		}
	}
	return "", false
}

// run executes one agent CLI command and returns its stdout.
func (e env) run(cli string, args ...string) (string, error) {
	path, ok := e.lookPath(cli)
	if !ok {
		return "", fmt.Errorf("%s not found on PATH", cli)
	}
	var stdout, stderr bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = e.vars
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A grandchild (npm, npx) can outlive the killed CLI and hold the pipes;
	// stop waiting for them shortly after the timeout.
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("%s %s: no answer after %s", cli, strings.Join(args, " "), cliTimeout)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s %s: %s", cli, strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

// Run executes `nod setup` with args and returns the process exit code:
// 0 success, 1 an agent failed, 2 usage error.
func Run(args []string, vars []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	agentList := fs.String("agents", "", "")
	allDetected := fs.Bool("all-detected", false, "")
	dryRun := fs.Bool("dry-run", false, "")
	upgrade := fs.Bool("upgrade", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stderr, Usage)
			return 0
		}
		fmt.Fprintf(stderr, "nod setup: %v\n%s", err, Usage)
		return 2
	}
	if fs.NArg() > 0 || (*agentList != "" && *allDetected) {
		fmt.Fprint(stderr, Usage)
		return 2
	}
	if !semverRe.MatchString(AdapterVersion) {
		fmt.Fprintf(stderr, "nod setup: invalid adapter version %q (want X.Y.Z, e.g. 1.2.3)\n", AdapterVersion)
		return 1
	}
	e := env{vars: vars, dryRun: *dryRun, out: stdout}

	if !e.dryRun && !*upgrade {
		if err := e.checkCore(); err != nil {
			fmt.Fprintf(stderr, "nod setup: %v\n", err)
			return 1
		}
	}

	var detected []string
	for _, a := range agents {
		if _, ok := e.lookPath(a.cli); ok {
			detected = append(detected, a.name)
		}
	}

	var chosen []string
	styled := false // results get icons and colour after the interactive picker
	switch {
	case *upgrade && *agentList == "":
		chosen = detected
		if len(chosen) == 0 {
			fmt.Fprintln(stdout, "no supported agent found on PATH")
			return 0
		}
	case *agentList != "":
		var err error
		if chosen, err = parseAgents(*agentList); err != nil {
			fmt.Fprintf(stderr, "nod setup: %v\n", err)
			return 2
		}
	case *allDetected:
		chosen = detected
		if len(chosen) == 0 {
			fmt.Fprintln(stdout, "no supported agent found on PATH")
			return 0
		}
	default:
		if !isTerminal(stdin) {
			fmt.Fprint(stderr, "nod setup: no terminal to ask on: pass --agents a,b or --all-detected\n"+Usage)
			return 2
		}
		var ok bool
		var err error
		chosen, ok, err = runPicker(names(), detected, stdin, stdout)
		if err != nil {
			fmt.Fprintf(stderr, "nod setup: %v\n", err)
			return 1
		}
		if !ok || len(chosen) == 0 {
			fmt.Fprintln(stdout, "nothing chosen, nothing changed")
			return 0
		}
		styled = true
		e.styled = true
		fmt.Fprintln(stdout, titleStyle.Render("nod setup"))
	}

	code := 0
	result := func(name, status, detail string) {
		fmt.Fprintln(stdout, resultLine(styled, name, status, detail))
	}
	for _, a := range agents {
		if !contains(chosen, a.name) {
			continue
		}
		if _, ok := e.lookPath(a.cli); !ok {
			result(a.name, "skipped", a.cli+" not found on PATH")
			continue
		}
		var changed bool
		var err error
		if styled && !e.dryRun {
			spin(stdout, a.name, "installing…", func() { changed, err = e.apply(a.name, *upgrade) })
		} else {
			changed, err = e.apply(a.name, *upgrade)
		}
		var skip errSkipped
		switch {
		case errors.As(err, &skip):
			result(a.name, "skipped", skip.reason)
		case err != nil:
			result(a.name, "failed", err.Error())
			code = 1
		case e.dryRun:
			// configure already printed this agent's plan.
		case changed:
			result(a.name, "configured", "")
		default:
			result(a.name, "already configured", "")
		}
	}
	if e.dryRun {
		msg := "dry run: nothing changed"
		if styled {
			msg = subStyle.Render("Dry run: nothing changed. Run without --dry-run to install.")
		}
		fmt.Fprintln(stdout, msg)
	}
	return code
}

// checkCore requires the nod core every adapter calls: NOD_BIN or nod on PATH.
func (e env) checkCore() error {
	if bin := e.get("NOD_BIN"); bin != "" {
		if _, err := os.Stat(bin); err != nil {
			return fmt.Errorf("NOD_BIN=%s: %v", bin, err)
		}
		return nil
	}
	if _, ok := e.lookPath("nod"); !ok {
		return errors.New("the nod core is not on PATH (adapters call it): install it first or set NOD_BIN")
	}
	return nil
}

func names() []string {
	out := make([]string, len(agents))
	for i, a := range agents {
		out[i] = a.name
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// parseAgents validates a comma-separated agent list.
func parseAgents(list string) ([]string, error) {
	var out []string
	for _, n := range strings.Split(list, ",") {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if !contains(names(), n) {
			return nil, fmt.Errorf("unknown agent %q (valid: %s)", n, strings.Join(names(), ", "))
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--agents is empty (valid: %s)", strings.Join(names(), ", "))
	}
	return out, nil
}

// isTerminal reports whether r is an interactive terminal.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	// /dev/null is a character device too, but nobody answers on it.
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}

// apply configures one agent, or with upgrade re-pins an existing install.
func (e env) apply(name string, upgrade bool) (bool, error) {
	if upgrade {
		return e.upgradeAgent(name)
	}
	return e.configure(name)
}

// configure sets up one agent and reports whether anything changed.
func (e env) configure(name string) (bool, error) {
	switch name {
	case "claude-code":
		return e.claudeCode()
	case "opencode":
		return e.opencode()
	case "codex":
		return e.codex()
	case "pi":
		return e.piPackage("pi", "pi")
	case "gentle-shell":
		// Gentle Shell runs Pi with its own agent home; `gentle-shell -- <args>`
		// hands the arguments to that Pi.
		return e.piPackage("gentle-shell", "gentle-shell", "--")
	case "antigravity":
		return e.antigravity()
	}
	return false, fmt.Errorf("unknown agent %q", name)
}

// plan prints one dry-run step.
func (e env) plan(name, format string, a ...any) {
	fmt.Fprintln(e.out, planLine(e.styled, name, fmt.Sprintf(format, a...)))
}

// repo returns the nod checkout the repo-based installs read from.
func (e env) repo() (string, error) {
	r := e.get("NOD_REPO")
	if r == "" {
		return "", errSkipped{"installs from a nod checkout: set NOD_REPO to it"}
	}
	// The agents resolve this path later, from another directory.
	return filepath.Abs(r)
}

// claudeCode installs the Claude Code plugin. With NOD_REPO it uses the
// checkout's local marketplace (nod-local, development); otherwise the
// marketplace `nod` published in the repository root, added at the release tag
// so the relative plugin source resolves to this version's files.
func (e env) claudeCode() (bool, error) {
	market := "blak0p/nod#core-v" + AdapterVersion
	name := "nod"
	if e.get("NOD_REPO") != "" {
		repo, err := e.repo()
		if err != nil {
			return false, err
		}
		market = filepath.Join(repo, "adapters", "claude-code")
		name = "nod-local"
	}
	id := "nod@" + name
	if e.dryRun {
		e.plan("claude-code", "run: claude plugin marketplace add %s", market)
		e.plan("claude-code", "run: claude plugin install %s", id)
		return false, nil
	}
	changed := false
	list, err := e.run("claude", "plugin", "marketplace", "list")
	if err != nil {
		return false, err
	}
	if !hasMarketplace(list, name) {
		if _, err := e.run("claude", "plugin", "marketplace", "add", market); err != nil {
			return false, err
		}
		changed = true
	}
	if list, err = e.run("claude", "plugin", "list"); err != nil {
		return changed, err
	}
	if !hasWord(list, id) {
		if _, err := e.run("claude", "plugin", "install", id); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

func (e env) opencode() (bool, error) {
	if e.dryRun {
		e.plan("opencode", "run: opencode plugin add %s", pkg("nod-opencode"))
		return false, nil
	}
	list, err := e.run("opencode", "plugin", "list")
	if err != nil {
		return false, err
	}
	if hasPackage(list, "nod-opencode") {
		return false, nil
	}
	if _, err := e.run("opencode", "plugin", "add", pkg("nod-opencode")); err != nil {
		return false, err
	}
	return true, nil
}

// piPackage installs the @blak0p/nod-pi package into a Pi home through cli (plus
// any prefix arguments), after checking its package list.
func (e env) piPackage(name, cli string, prefix ...string) (bool, error) {
	args := func(a ...string) []string { return append(append([]string{}, prefix...), a...) }
	if e.dryRun {
		e.plan(name, "run: %s %s", cli, strings.Join(args("install", "npm:"+pkg("@blak0p/nod-pi")), " "))
		return false, nil
	}
	list, err := e.run(cli, args("list")...)
	if err != nil {
		return false, err
	}
	if hasPackage(list, "npm:@blak0p/nod-pi") {
		return false, nil
	}
	if _, err := e.run(cli, args("install", "npm:"+pkg("@blak0p/nod-pi"))...); err != nil {
		return false, err
	}
	return true, nil
}

func (e env) codex() (bool, error) {
	config := filepath.Join(e.get("HOME"), ".codex", "config.toml")
	if e.dryRun {
		e.plan("codex", "run: codex mcp add nod -- npx -y %s", pkg("nod-codex"))
		e.plan("codex", "add to [mcp_servers.nod] in %s: %s", config, settingKeys())
		return false, nil
	}
	data, err := os.ReadFile(config)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	changed := false
	if _, _, found := tomlTable(string(data), "mcp_servers", "nod"); !found {
		if _, err := e.run("codex", "mcp", "add", "nod", "--", "npx", "-y", pkg("nod-codex")); err != nil {
			return false, err
		}
		changed = true
		if data, err = os.ReadFile(config); err != nil && !errors.Is(err, os.ErrNotExist) {
			return changed, err
		}
	}
	updated := addCodexSettings(string(data))
	if updated == string(data) {
		return changed, nil
	}
	if err := writeAtomic(config, []byte(updated), 0o600); err != nil {
		return changed, err
	}
	return true, nil
}

// writeAtomic replaces path with data through a temp file and a rename in the
// same directory, so an interruption never leaves a truncated file. An
// existing file keeps its mode; a new one gets mode.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	// A symlinked config (dotfiles managers) is updated at its target, so
	// the link survives.
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".nod-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func settingKeys() string {
	keys := make([]string, len(codexSettings))
	for i, set := range codexSettings {
		keys[i] = set.name
	}
	return strings.Join(keys, ", ")
}

// tomlTable finds the [name] table in a TOML document and returns the byte
// range of its body (after the header line, up to the next table header).
func tomlTable(doc string, name ...string) (start, end int, found bool) {
	want := strings.Join(name, "\x00")
	pos := 0
	for pos <= len(doc) {
		lineEnd := strings.IndexByte(doc[pos:], '\n')
		next := len(doc)
		if lineEnd >= 0 {
			next = pos + lineEnd + 1
		}
		line := strings.TrimSpace(doc[pos:next])
		if found && strings.HasPrefix(line, "[") {
			return start, pos, true
		}
		if path, ok := tableHeader(line); !found && ok && strings.Join(path, "\x00") == want {
			found, start = true, next
		}
		if next >= len(doc) {
			break
		}
		pos = next
	}
	if found {
		return start, len(doc), true
	}
	return 0, 0, false
}

// addCodexSettings returns doc with [mcp_servers.nod] holding every required
// setting: missing keys are inserted right after the table header, and a
// missing table is appended whole (npx runs the published nod-codex).
func addCodexSettings(doc string) string {
	nl := "\n"
	if strings.Contains(doc, "\r\n") {
		nl = "\r\n" // keep the file's own line endings
	}
	start, end, found := tomlTable(doc, "mcp_servers", "nod")
	if !found {
		var b strings.Builder
		b.WriteString(doc)
		if doc != "" && !strings.HasSuffix(doc, "\n") {
			b.WriteString(nl)
		}
		if doc != "" {
			b.WriteString(nl)
		}
		b.WriteString("[mcp_servers.nod]" + nl + `command = "npx"` + nl + `args = ["-y", "` + pkg("nod-codex") + `"]` + nl)
		for _, set := range codexSettings {
			fmt.Fprintf(&b, "%s = %s%s", set.name, set.value, nl)
		}
		return b.String()
	}
	body := doc[start:end]
	var missing strings.Builder
	for _, set := range codexSettings {
		if !hasTomlKey(body, set.name) {
			fmt.Fprintf(&missing, "%s = %s%s", set.name, set.value, nl)
		}
	}
	if missing.Len() == 0 {
		return doc
	}
	prefix := doc[:start]
	if !strings.HasSuffix(prefix, "\n") {
		prefix += nl
	}
	return prefix + missing.String() + doc[start:]
}

// tableHeader parses a TOML [table] header line into its key path, so
// `[ mcp_servers."nod" ] # note` and `[mcp_servers.nod]` name the same table.
// Array-of-tables headers ([[x]]) and malformed lines are not tables.
func tableHeader(line string) ([]string, bool) {
	if !strings.HasPrefix(line, "[") || strings.HasPrefix(line, "[[") {
		return nil, false
	}
	var path []string
	var part strings.Builder
	quote, inPart := byte(0), false
	for i := 1; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' && i+1 < len(line) {
				i++
				part.WriteByte(line[i])
			} else if c == quote {
				quote = 0
			} else {
				part.WriteByte(c)
			}
		case c == '"' || c == '\'':
			quote, inPart = c, true
		case c == '.' || c == ']':
			if !inPart {
				return nil, false
			}
			path = append(path, part.String())
			part.Reset()
			inPart = false
			if c == ']' {
				rest := strings.TrimSpace(line[i+1:])
				return path, rest == "" || strings.HasPrefix(rest, "#")
			}
		case c == ' ' || c == '\t':
		default:
			part.WriteByte(c)
			inPart = true
		}
	}
	return nil, false
}

func hasTomlKey(body, key string) bool {
	for _, line := range strings.Split(body, "\n") {
		k, _, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == key {
			return true
		}
	}
	return false
}

// hasPackage reports whether a package list shows name, at any version
// (upgrading an older pin is `nod update`'s job, not setup's).
func hasPackage(out, name string) bool {
	for _, f := range strings.Fields(out) {
		if f == name || strings.HasPrefix(f, name+"@") {
			return true
		}
	}
	return false
}

// hasMarketplace reports whether a `claude plugin marketplace list` output has
// an entry named name: a line that starts with it (after list markers), not a
// word that merely appears in another entry's details.
func hasMarketplace(out, name string) bool {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		for len(f) > 0 && (f[0] == "❯" || f[0] == "-" || f[0] == "•" || f[0] == "*" || f[0] == ">") {
			f = f[1:]
		}
		if len(f) > 0 && f[0] == name {
			return true
		}
	}
	return false
}

// installedVersion returns the version a package list shows for name
// ("name@1.2.3", "name  1.2.3" or opencode's "-  1.2.3  name" columns), and
// whether name is listed at all.
func installedVersion(out, name string) (version string, present bool) {
	for _, line := range strings.Split(out, "\n") {
		if v, ok := lineVersion(strings.Fields(line), name); ok {
			if v != "" {
				return v, true
			}
			present = true
		}
	}
	return "", present
}

// lineVersion looks for name in one list line and the version next to it.
func lineVersion(fields []string, name string) (version string, present bool) {
	for i, f := range fields {
		if f == name {
			present = true
			if i+1 < len(fields) && semverRe.MatchString(fields[i+1]) {
				return fields[i+1], true
			}
			if i > 0 && semverRe.MatchString(fields[i-1]) {
				return fields[i-1], true
			}
		} else if v, ok := strings.CutPrefix(f, name+"@"); ok {
			return v, true
		}
	}
	return "", present
}

// hasWord reports whether word appears in out as a whole whitespace-separated field.
func hasWord(out, word string) bool {
	for _, f := range strings.Fields(out) {
		if f == word {
			return true
		}
	}
	return false
}

// agyPlugin returns the contents of the plugin's two files for this install:
// from the NOD_REPO checkout (mcp server = the checkout's codex server.js), or
// from the published nod-antigravity@AdapterVersion tarball (mcp server =
// npx nod-codex@AdapterVersion).
func (e env) agyPlugin() (plugin, mcp []byte, err error) {
	if e.get("NOD_REPO") == "" {
		return e.agyFromRelease()
	}
	repo, err := e.repo()
	if err != nil {
		return nil, nil, err
	}
	src := filepath.Join(repo, "adapters", "antigravity", "nod")
	server := filepath.Join(repo, "adapters", "codex", "src", "server.js")
	if _, err := os.Stat(server); err != nil {
		return nil, nil, fmt.Errorf("missing %s", server)
	}
	if plugin, err = os.ReadFile(filepath.Join(src, "plugin.json")); err != nil {
		return nil, nil, err
	}
	tmpl, err := os.ReadFile(filepath.Join(src, "mcp_config.json"))
	if err != nil {
		return nil, nil, err
	}
	mcp, err = renderAgyMCP(tmpl, server)
	return plugin, mcp, err
}

// maxPluginFile bounds one file read out of the downloaded tarball.
const maxPluginFile = 1 << 20

// agyFromRelease downloads nod-antigravity@AdapterVersion with npm into a
// fresh temp dir and reads its two plugin files in memory (no tar binary, no
// extraction to disk, so nothing in the archive can choose a path).
func (e env) agyFromRelease() (plugin, mcp []byte, err error) {
	if _, ok := e.lookPath("npm"); !ok {
		return nil, nil, errSkipped{"npm not found on PATH: needed to download " + pkg("nod-antigravity") + " (or set NOD_REPO to a nod checkout)"}
	}
	dir, err := os.MkdirTemp("", "nod-agy-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	if _, err := e.run("npm", "pack", pkg("nod-antigravity"), "--pack-destination", dir); err != nil {
		return nil, nil, err
	}
	tgzs, _ := filepath.Glob(filepath.Join(dir, "*.tgz"))
	if len(tgzs) != 1 {
		return nil, nil, fmt.Errorf("npm pack %s: expected one .tgz, found %d", pkg("nod-antigravity"), len(tgzs))
	}
	files, err := readTarball(tgzs[0], "package/nod/plugin.json", "package/nod/mcp_config.json")
	if err != nil {
		return nil, nil, err
	}
	mcp, err = renderAgyMCPRelease(files["package/nod/mcp_config.json"], AdapterVersion)
	return files["package/nod/plugin.json"], mcp, err
}

// readTarball returns the named regular files of a .tgz.
func readTarball(path string, names ...string) (map[string][]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.Base(path), err)
	}
	defer gz.Close()
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	got := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %v", filepath.Base(path), err)
		}
		if !want[h.Name] || h.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxPluginFile+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxPluginFile {
			return nil, fmt.Errorf("%s: %s is too large", filepath.Base(path), h.Name)
		}
		got[h.Name] = data
	}
	for _, n := range names {
		if _, ok := got[n]; !ok {
			return nil, fmt.Errorf("%s: missing %s", filepath.Base(path), n)
		}
	}
	return got, nil
}

func (e env) antigravity() (bool, error) {
	dest := e.get("AGY_PLUGINS_DIR")
	if dest == "" {
		dest = filepath.Join(e.get("HOME"), ".gemini", "config", "plugins")
	}
	dest = filepath.Join(dest, "nod")
	if e.dryRun {
		if e.get("NOD_REPO") == "" {
			e.plan("antigravity", "run: npm pack %s, then write plugin.json and mcp_config.json (nod-codex@%s) to %s", pkg("nod-antigravity"), AdapterVersion, dest)
		} else {
			e.plan("antigravity", "write plugin.json and mcp_config.json to %s", dest)
		}
		return false, nil
	}
	plugin, mcp, err := e.agyPlugin()
	if err != nil {
		return false, err
	}
	changed := false
	// An older install shipped a force_ask hook; only those two paths go.
	for _, stale := range []string{"hooks.json", "hooks"} {
		p := filepath.Join(dest, stale)
		if _, err := os.Lstat(p); err == nil {
			if err := os.RemoveAll(p); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return changed, err
	}
	for file, content := range map[string][]byte{"plugin.json": plugin, "mcp_config.json": mcp} {
		p := filepath.Join(dest, file)
		if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, content) {
			continue
		}
		if err := os.WriteFile(p, content, 0o644); err != nil {
			return changed, err
		}
		changed = true
	}
	return changed, nil
}

// renderAgyMCP fills the codex server path into the plugin's mcp_config.json
// template (command node), as adapters/antigravity/install.sh does.
func renderAgyMCP(data []byte, server string) ([]byte, error) {
	return editAgyMCP(data, func(nod map[string]any) {
		// Keep the template's extra args (--adapter antigravity) after the server.
		var rest []any
		if args, ok := nod["args"].([]any); ok {
			for i, a := range args {
				if s, ok := a.(string); ok && strings.HasPrefix(s, "-") && strings.Contains(strings.Join(anyStrings(args[:i]), " "), "nod-codex") {
					rest = args[i:]
					break
				}
			}
		}
		nod["command"] = "node"
		nod["args"] = append([]any{server}, rest...)
	})
}

func anyStrings(in []any) []string {
	out := make([]string, 0, len(in))
	for _, a := range in {
		if s, ok := a.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// renderAgyMCPRelease pins the published template's nod-codex@__NOD_VERSION__
// to version.
func renderAgyMCPRelease(data []byte, version string) ([]byte, error) {
	return editAgyMCP(data, func(nod map[string]any) {
		args, _ := nod["args"].([]any)
		for i, a := range args {
			if s, ok := a.(string); ok {
				args[i] = strings.ReplaceAll(s, "__NOD_VERSION__", version)
			}
		}
	})
}

func editAgyMCP(data []byte, edit func(nod map[string]any)) ([]byte, error) {
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("mcp_config.json: %v", err)
	}
	servers, _ := cfg["mcpServers"].(map[string]any)
	nod, _ := servers["nod"].(map[string]any)
	if nod == nil {
		return nil, fmt.Errorf("mcp_config.json: no mcpServers.nod")
	}
	edit(nod)
	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}
