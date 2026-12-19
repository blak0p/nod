// Package update implements `nod update` and the new-version notice. It
// mirrors install.sh: the latest release is the first non-draft,
// non-prerelease GitHub release of blak0p/nod whose tag starts with core-v,
// assets are named nod-<goos>-<goarch> (.exe on windows) and verified against
// checksums.txt, failing closed.
package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	repo         = "blak0p/nod"
	tagPrefix    = "core-v"
	DefaultAPI   = "https://api.github.com"
	DefaultBase  = "https://github.com"
	noticeTTL    = 24 * time.Hour
	noticeWait   = 2 * time.Second
	downloadWait = 60 * time.Second
)

// Config holds everything Run needs; all of it is injectable for tests.
type Config struct {
	Exe     string // path of the running binary to replace
	GOOS    string
	GOARCH  string
	Current string // running version, X.Y.Z
	APIURL  string // default DefaultAPI
	BaseURL string // default DefaultBase
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Client  *http.Client // default: 60s timeout
	// SetupUpgrade, when set, runs the adapter re-pin (`setup --upgrade`)
	// instead of executing "<Exe> setup --upgrade". Tests use it to observe
	// the re-pin without executing a real binary.
	SetupUpgrade func(stdin io.Reader, stdout, stderr io.Writer) error
}

var semverRe = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

func parse(v string) ([3]int, bool) {
	var out [3]int
	m := semverRe.FindStringSubmatch(v)
	if m == nil {
		return out, false
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// newer reports whether a is a higher version than b.
func newer(a, b string) bool {
	pa, ok1 := parse(a)
	pb, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

// latest returns the newest core release version (without the tag prefix).
func latest(client *http.Client, api string) (string, error) {
	resp, err := client.Get(strings.TrimRight(api, "/") + "/repos/" + repo + "/releases?per_page=30")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("release list: HTTP %d", resp.StatusCode)
	}
	var rels []struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rels); err != nil {
		return "", err
	}
	for _, r := range rels {
		if r.Draft || r.Prerelease || !strings.HasPrefix(r.Tag, tagPrefix) {
			continue
		}
		v := strings.TrimPrefix(r.Tag, tagPrefix)
		if _, ok := parse(v); ok {
			return v, nil
		}
	}
	return "", fmt.Errorf("no %s* release of %s found", tagPrefix, repo)
}

// Run executes `nod update [--check] [--version X.Y.Z]` and returns the exit code.
func Run(args []string, cfg Config) int {
	if cfg.APIURL == "" {
		cfg.APIURL = DefaultAPI
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBase
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: downloadWait}
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(cfg.Stderr, "nod update: "+format+"\n", a...)
		return code
	}
	check, version := false, ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--check":
			check = true
		case "--version":
			if i+1 >= len(args) {
				return fail(2, "--version needs a value")
			}
			i++
			version = strings.TrimPrefix(strings.TrimPrefix(args[i], tagPrefix), "v")
			if _, ok := parse(version); !ok {
				return fail(2, "invalid version %q: want X.Y.Z", args[i])
			}
		default:
			return fail(2, "unknown argument %q\nusage: nod update [--check] [--version X.Y.Z]", args[i])
		}
	}

	target := version
	if target == "" {
		v, err := latest(cfg.Client, cfg.APIURL)
		if err != nil {
			return fail(1, "%v", err)
		}
		target = v
	}
	// Without --version only a newer release counts; an explicit version may
	// be any different one (including a downgrade).
	needed := target != cfg.Current
	if version == "" {
		needed = newer(target, cfg.Current)
	}
	if !needed {
		fmt.Fprintf(cfg.Stdout, "nod is up to date (%s)\n", cfg.Current)
		if check {
			return 0
		}
		// The core is current, but an installed adapter may still be pinned
		// to an older version: re-pin through each agent's own channel,
		// exactly as after replacing the binary. setup --upgrade reports
		// per agent what changed (or that it is already configured).
		if err := runSetupUpgrade(cfg); err != nil {
			hint := fmt.Sprintf("the core is already %s but re-pinning the agents failed; run `nod setup --upgrade` to retry", cfg.Current)
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return fail(ee.ExitCode(), "%s", hint)
			}
			return fail(1, "running setup --upgrade: %v\nnod update: %s", err, hint)
		}
		return 0
	}
	if check {
		fmt.Fprintf(cfg.Stdout, "update available: %s -> %s (run `nod update`)\n", cfg.Current, target)
		return 0
	}

	assetName := "nod-" + cfg.GOOS + "-" + cfg.GOARCH
	if cfg.GOOS == "windows" {
		assetName += ".exe"
	}
	base := strings.TrimRight(cfg.BaseURL, "/") + "/" + repo + "/releases/download/" + tagPrefix + target
	sums, err := fetch(cfg.Client, base+"/checksums.txt", 1<<20)
	if err != nil {
		return fail(1, "%v", err)
	}
	expected := ""
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[1] == assetName {
			expected = f[0]
			break
		}
	}
	if expected == "" {
		return fail(1, "checksums.txt has no entry for %s", assetName)
	}
	dir := filepath.Dir(cfg.Exe)
	tmp, err := os.CreateTemp(dir, ".nod-update-*")
	if err != nil {
		return fail(1, "cannot write next to %s: %v", cfg.Exe, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { tmp.Close(); os.Remove(tmpName) }
	sum, err := download(cfg.Client, base+"/"+assetName, tmp)
	if err != nil {
		cleanup()
		return fail(1, "%v", err)
	}
	if !strings.EqualFold(sum, expected) {
		cleanup()
		return fail(1, "checksum mismatch for %s: expected %s, got %s; nothing was installed", assetName, expected, sum)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fail(1, "%v", err)
	}
	if err := os.Chmod(tmpName, 0o755); err != nil {
		cleanup()
		return fail(1, "%v", err)
	}
	if err := replace(tmpName, cfg.Exe, cfg.GOOS == "windows"); err != nil {
		os.Remove(tmpName)
		return fail(1, "could not replace %s: %v", cfg.Exe, err)
	}
	fmt.Fprintf(cfg.Stdout, "nod updated: %s -> %s\n", cfg.Current, target)

	if err := runSetupUpgrade(cfg); err != nil {
		// The core is already replaced and a re-run of `nod update` would say
		// it is up to date, so tell the user how to finish the re-pin.
		hint := "the core is now " + target + " but re-pinning the agents failed; run `nod setup --upgrade` to retry"
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return fail(ee.ExitCode(), "%s", hint)
		}
		return fail(1, "running setup --upgrade: %v\nnod update: %s", err, hint)
	}
	return 0
}

// runSetupUpgrade re-pins the installed adapters through each agent's own
// channel by running `setup --upgrade` in the (possibly just replaced) binary,
// so the fresh binary's setup logic is what runs. Config.SetupUpgrade, when
// set, replaces that execution (tests).
func runSetupUpgrade(cfg Config) error {
	if cfg.SetupUpgrade != nil {
		return cfg.SetupUpgrade(cfg.Stdin, cfg.Stdout, cfg.Stderr)
	}
	cmd := exec.Command(cfg.Exe, "setup", "--upgrade")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = cfg.Stdin, cfg.Stdout, cfg.Stderr
	return cmd.Run()
}

// replace moves src over dst. On Windows a running exe cannot be overwritten,
// so the old one is moved aside first (and restored if the move fails).
func replace(src, dst string, windows bool) error {
	if !windows {
		return os.Rename(src, dst)
	}
	old := dst + ".old"
	os.Remove(old)
	if err := os.Rename(dst, old); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		os.Rename(old, dst)
		return err
	}
	return nil
}

func fetch(c *http.Client, url string, max int64) ([]byte, error) {
	resp, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download failed: %s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

func download(c *http.Client, url string, w io.Writer) (string, error) {
	resp, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: %s: HTTP %d", url, resp.StatusCode)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, 512<<20)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// NoticeConfig configures the new-version notice.
type NoticeConfig struct {
	Current  string
	APIURL   string // default DefaultAPI
	CacheDir string // e.g. os.UserCacheDir()/nod; "" disables caching
	Now      func() time.Time
	Stderr   io.Writer
	Disabled bool // NOD_NO_UPDATE_NOTIFIER=1
}

type cacheFile struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"` // empty when the check failed
}

// Notice prints a one-line hint on stderr when a newer release exists. It
// checks the network at most once per 24h and is silent on any error.
func Notice(cfg NoticeConfig) {
	// Without a cache there is no 24h throttle: skip rather than query
	// GitHub on every run.
	if cfg.Disabled || cfg.Stderr == nil || cfg.CacheDir == "" {
		return
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.APIURL == "" {
		cfg.APIURL = DefaultAPI
	}
	path := ""
	var c cacheFile
	if cfg.CacheDir != "" {
		path = filepath.Join(cfg.CacheDir, "update-check.json")
		if b, err := os.ReadFile(path); err == nil {
			json.Unmarshal(b, &c)
		}
	}
	now := cfg.Now()
	if c.CheckedAt.IsZero() || now.Sub(c.CheckedAt) >= noticeTTL || now.Before(c.CheckedAt) {
		v, _ := latest(&http.Client{Timeout: noticeWait}, cfg.APIURL)
		c = cacheFile{CheckedAt: now, Latest: v}
		if path != "" {
			if b, err := json.Marshal(c); err == nil && os.MkdirAll(cfg.CacheDir, 0o755) == nil {
				os.WriteFile(path, b, 0o644)
			}
		}
	}
	if c.Latest != "" && newer(c.Latest, cfg.Current) {
		fmt.Fprintf(cfg.Stderr, "nod %s is available (you have %s). Run `nod update` to upgrade.\n", c.Latest, cfg.Current)
	}
}
