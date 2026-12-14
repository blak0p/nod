package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// upgradeAgent re-pins nod in one agent where it is already configured, and
// reports whether anything changed. An agent without nod is errNotConfigured:
// upgrading never installs anything new.
func (e env) upgradeAgent(name string) (bool, error) {
	switch name {
	case "claude-code":
		return e.claudeCodeUpgrade()
	case "opencode":
		return e.upgradePackage("opencode", "nod-opencode", pkg("nod-opencode"), "plugin", "list")
	case "codex":
		return e.codexUpgrade()
	case "pi":
		return e.upgradePackage("pi", "npm:@blak0p/nod-pi", "npm:"+pkg("@blak0p/nod-pi"), "list")
	case "gentle-shell":
		return e.upgradePackage("gentle-shell", "npm:@blak0p/nod-pi", "npm:"+pkg("@blak0p/nod-pi"), "--", "list")
	case "antigravity":
		return e.antigravityUpgrade()
	}
	return false, errors.New("unknown agent " + name)
}

// marketplace is one entry of `claude plugin marketplace list --json`.
type marketplace struct {
	Name string `json:"name"`
	Repo string `json:"repo"`
	Ref  string `json:"ref"`
}

// findMarketplace returns the named entry of `claude plugin marketplace list
// --json`. Text before the JSON array (a CLI banner) is ignored.
func findMarketplace(out, name string) (m marketplace, found bool, err error) {
	i := strings.Index(out, "[")
	if i < 0 {
		return m, false, fmt.Errorf("claude plugin marketplace list --json: no JSON list in output")
	}
	var list []marketplace
	if err := json.NewDecoder(strings.NewReader(out[i:])).Decode(&list); err != nil {
		return m, false, fmt.Errorf("claude plugin marketplace list --json: %v", err)
	}
	for _, e := range list {
		if e.Name == name {
			return e, true, nil
		}
	}
	return m, false, nil
}

func (e env) claudeCodeUpgrade() (bool, error) {
	market, name := "blak0p/nod#core-v"+AdapterVersion, "nod"
	local := e.get("NOD_REPO") != ""
	if local {
		name = "nod-local"
	}
	plugins, err := e.run("claude", "plugin", "list")
	if err != nil {
		return false, err
	}
	id := "nod@" + name
	installed := hasWord(plugins, id)
	if local {
		if !installed {
			return false, errNotConfigured
		}
		return false, nil // a checkout has no tag to pin
	}
	list, err := e.run("claude", "plugin", "marketplace", "list", "--json")
	if err != nil {
		return false, err
	}
	current, present, err := findMarketplace(list, name)
	if err != nil {
		return false, err
	}
	// Without the plugin, only a surviving nod marketplace (a failed earlier
	// upgrade) counts as configured and gets repaired.
	if !installed && !(present && current.Repo == "blak0p/nod") {
		return false, errNotConfigured
	}
	atPin := present && current.Repo == "blak0p/nod" && current.Ref == "core-v"+AdapterVersion
	if installed && atPin {
		return false, nil
	}
	if e.dryRun {
		e.plan("claude-code", "run: claude plugin marketplace remove %s, then add %s", name, market)
		return false, nil
	}
	if !atPin {
		if present {
			if _, err := e.run("claude", "plugin", "marketplace", "remove", name); err != nil {
				return false, err
			}
		}
		if _, err := e.run("claude", "plugin", "marketplace", "add", market); err != nil {
			if present {
				// Put the previous source back so nod is not lost.
				previous := current.Repo
				if current.Ref != "" {
					previous += "#" + current.Ref
				}
				if _, rerr := e.run("claude", "plugin", "marketplace", "add", previous); rerr == nil && installed {
					if out, lerr := e.run("claude", "plugin", "list"); lerr == nil && !hasWord(out, id) {
						_, _ = e.run("claude", "plugin", "install", id)
					}
				}
			}
			return true, err
		}
	}
	// Removing a marketplace can uninstall its plugins: restore the install.
	if plugins, err = e.run("claude", "plugin", "list"); err != nil {
		return true, err
	}
	if !hasWord(plugins, id) {
		if _, err := e.run("claude", "plugin", "install", id); err != nil {
			return true, err
		}
	}
	return true, nil
}

// upgradePackage reinstalls an opencode/pi package at the pinned version when
// the list shows nod at another one. listArgs is the CLI's list command, spec
// the pinned package spec to install, key how the list names the package.
func (e env) upgradePackage(cli, key, spec string, listArgs ...string) (bool, error) {
	out, err := e.run(cli, listArgs...)
	if err != nil {
		return false, err
	}
	version, present := installedVersion(out, key)
	if !present {
		return false, errNotConfigured
	}
	if version == AdapterVersion {
		return false, nil
	}
	var install []string
	switch cli {
	case "opencode":
		install = []string{"plugin", "add", spec}
	case "gentle-shell":
		install = []string{"--", "install", spec}
	default:
		install = []string{"install", spec}
	}
	if e.dryRun {
		e.plan(cli, "run: %s %s", cli, strings.Join(install, " "))
		return false, nil
	}
	if _, err := e.run(cli, install...); err != nil {
		return false, err
	}
	return true, nil
}

var codexSpecRe = regexp.MustCompile(`"nod-codex(?:@[^"]*)?"`)

// pinCodexArgs rewrites the nod-codex entry of the args line of
// [mcp_servers.nod] to the pinned version. found reports whether the table
// exists; the returned doc keeps every other byte, line endings included.
func pinCodexArgs(doc string) (out string, found bool) {
	start, end, found := tomlTable(doc, "mcp_servers", "nod")
	if !found {
		return doc, false
	}
	lines := strings.SplitAfter(doc[start:end], "\n")
	for i, line := range lines {
		if k, _, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == "args" {
			lines[i] = codexSpecRe.ReplaceAllLiteralString(line, `"`+pkg("nod-codex")+`"`)
		}
	}
	return doc[:start] + strings.Join(lines, "") + doc[end:], true
}

func (e env) codexUpgrade() (bool, error) {
	config := filepath.Join(e.get("HOME"), ".codex", "config.toml")
	data, err := os.ReadFile(config)
	if errors.Is(err, os.ErrNotExist) {
		return false, errNotConfigured
	}
	if err != nil {
		return false, err
	}
	updated, found := pinCodexArgs(string(data))
	if !found {
		return false, errNotConfigured
	}
	if updated == string(data) {
		return false, nil
	}
	if e.dryRun {
		e.plan("codex", "pin nod-codex to %s in %s", AdapterVersion, config)
		return false, nil
	}
	if err := writeAtomic(config, []byte(updated), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func (e env) antigravityUpgrade() (bool, error) {
	dest := e.get("AGY_PLUGINS_DIR")
	if dest == "" {
		dest = filepath.Join(e.get("HOME"), ".gemini", "config", "plugins")
	}
	dest = filepath.Join(dest, "nod")
	if _, err := os.Stat(filepath.Join(dest, "plugin.json")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, errNotConfigured
		}
		return false, err
	}
	if e.dryRun {
		e.plan("antigravity", "re-render the plugin in %s at %s", dest, AdapterVersion)
		return false, nil
	}
	return e.antigravity()
}
