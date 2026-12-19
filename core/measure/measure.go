// Package measure keeps the local approval-time record (S10): how long the
// human took to approve a window. The record never leaves the machine and
// holds only a timestamp, the level and the milliseconds — never a command,
// reason, folder, program or secret.
package measure

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"time"
)

const (
	fileName  = "approvals.jsonl"
	maxLines  = 2000
	keepLines = 1000
)

// Stats summarises one level.
type Stats struct {
	Count  int
	Median time.Duration
}

type entry struct {
	T     int64  `json:"t"`
	Level string `json:"level"`
	MS    int64  `json:"ms"`
}

// Dir is the per-user cache directory of nod; unlike the repeat state it
// survives a reboot, because a week of data is needed.
func Dir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "nod"), nil
}

// File is the path of the record inside dir.
func File(dir string) string { return filepath.Join(dir, fileName) }

func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to use it", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	// Windows reports every directory as 0777: its access comes from the
	// inherited ACL of the user's profile, not from these bits.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("%s has mode %v and cannot be made 0700: %v", dir, info.Mode().Perm(), err)
		}
	}
	return nil
}

// refuseSymlink fails when path exists and is a symlink, so an append or a
// rewrite never lands in another file.
func refuseSymlink(path string) error {
	info, err := os.Lstat(path)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink; refusing to write it", path)
	}
	return nil
}

// Record appends one approval time and keeps the file bounded.
func Record(dir string, now time.Time, level string, d time.Duration) error {
	if err := ensureDir(dir); err != nil {
		return err
	}
	line, err := json.Marshal(entry{T: now.Unix(), Level: level, MS: d.Milliseconds()})
	if err != nil {
		return err
	}
	path := File(dir)
	if err := refuseSymlink(path); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	return rotate(dir, path)
}

// readRaw returns the well-formed lines (raw bytes) and entries of the file.
func readRaw(path string) ([]string, []entry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var raws []string
	var ents []entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var e entry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Level == "" {
			continue
		}
		raws = append(raws, sc.Text())
		ents = append(ents, e)
	}
	return raws, ents, sc.Err()
}

func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		n++
	}
	return n, sc.Err()
}

func rotate(dir, path string) error {
	n, err := countLines(path)
	if err != nil || n <= maxLines {
		return err
	}
	raws, _, err := readRaw(path)
	if err != nil {
		return err
	}
	if len(raws) > keepLines {
		raws = raws[len(raws)-keepLines:]
	}
	tmp, err := os.CreateTemp(dir, ".approvals-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	w := bufio.NewWriter(tmp)
	for _, l := range raws {
		w.WriteString(l)
		w.WriteByte('\n')
	}
	err = w.Flush()
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}

// Summary returns count and median per level for entries within window of
// now. A missing or unreadable file gives an empty map.
func Summary(dir string, now time.Time, window time.Duration) map[string]Stats {
	out := map[string]Stats{}
	_, ents, _ := readRaw(File(dir))
	cut := now.Add(-window).Unix()
	byLevel := map[string][]int64{}
	for _, e := range ents {
		if e.T >= cut && e.T <= now.Unix() {
			byLevel[e.Level] = append(byLevel[e.Level], e.MS)
		}
	}
	for lvl, v := range byLevel {
		sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
		n := len(v)
		med := v[n/2]
		if n%2 == 0 {
			med = (v[n/2-1] + v[n/2]) / 2
		}
		out[lvl] = Stats{Count: n, Median: time.Duration(med) * time.Millisecond}
	}
	return out
}
