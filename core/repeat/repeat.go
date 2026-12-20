// Package repeat remembers which approval identities were approved recently,
// so a later window can tell a repeated call from a new one and say which
// field is new. It stores only irreversible hashes (HMAC-SHA256 with a random
// per-state key kept in the same file): one hash per whole identity and one
// per single field (name + value). No plain folder, program or secret name is
// ever written. The file lives in a per-user directory under os.TempDir()
// (so a reboot clears it), is 0600, and is replaced atomically.
//
// API: Open(dir, now, ttl) -> Store; Store.Lookup(id) -> Result;
// Store.Record(id) after an approval. An undeterminable identity is never
// repeated and never recorded. Entries unused for longer than ttl are not
// repeated and are dropped on the next write. A corrupt or unreadable file is
// treated as empty and replaced on the next write. Concurrent writers use
// atomic rename: a lost update is possible, a torn file is not.
//
// TTL: DefaultTTL is 4 hours; "repeat_ttl" (a Go duration such as 4h or 30m)
// in the user's config.json overrides it through TTLFromConfig; invalid or
// non-positive values fall back to the default. NOD_REPEAT_TTL has no effect.
package repeat

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"

	"nod/core/identity"
)

// FileName is the state file inside the directory.
const FileName = "repeat.json"

// DefaultTTL is how long an unused entry stays repeated.
const DefaultTTL = 4 * time.Hour

// ConfigDir is the user-owned configuration directory of nod:
// os.UserConfigDir()/nod (~/.config/nod on Linux). os.UserConfigDir reads
// XDG_CONFIG_HOME/HOME (AppData on Windows) from nod's environment, which the
// agent's process provides: this keeps the TTL out of a plain variable, it
// does not defend against a malicious agent (outside the threat model).
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "nod"), nil
}

// ConfigFile is the configuration file inside ConfigDir.
const ConfigFile = "config.json"

// TTLFromConfig returns the TTL from <dir>/config.json
// (`{"repeat_ttl": "30m"}`, a Go duration), or DefaultTTL when the file is
// missing, unreadable, malformed, or the value is unparsable, zero or
// negative. The environment is deliberately not consulted: it comes from the
// agent-spawned process (L18a).
func TTLFromConfig(dir string) time.Duration {
	raw, err := os.ReadFile(filepath.Join(dir, ConfigFile))
	if err != nil {
		return DefaultTTL
	}
	var cfg struct {
		RepeatTTL string `json:"repeat_ttl"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return DefaultTTL
	}
	d, err := time.ParseDuration(cfg.RepeatTTL)
	if err != nil || d <= 0 {
		return DefaultTTL
	}
	return d
}

// Result is the outcome of a Lookup.
type Result struct {
	// Repeated: the whole identity was recorded and has not expired.
	Repeated bool
	// NewFields lists, in identity order, the field names whose value was not
	// seen (or expired). Empty when Repeated. For an undeterminable identity
	// it lists every field.
	NewFields []string
}

type entry struct {
	H string `json:"h"` // hash of the whole identity, or of one field
	T int64  `json:"t"` // last use, unix seconds
}

type state struct {
	Version int     `json:"version"`
	Key     string  `json:"key"` // hex random HMAC key
	Entries []entry `json:"entries"`
	Fields  []entry `json:"fields"`
}

// Store is the repeat state of one user.
type Store struct {
	dir   string
	now   func() time.Time
	ttl   time.Duration
	state state
}

// Open prepares dir (user-only) and loads the state. A missing, corrupt or
// unreadable file yields an empty state. now nil means time.Now; ttl <= 0
// means DefaultTTL.
func Open(dir string, now func() time.Time, ttl time.Duration) (*Store, error) {
	if now == nil {
		now = time.Now
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if err := prepareDir(dir); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, now: now, ttl: ttl}
	s.load()
	return s, nil
}

func (s *Store) path() string { return filepath.Join(s.dir, FileName) }

func (s *Store) load() {
	var st state
	raw, err := os.ReadFile(s.path())
	if err == nil && json.Unmarshal(raw, &st) == nil && st.Version == 1 {
		if k, err := hex.DecodeString(st.Key); err == nil && len(k) == 32 {
			s.state = st
			return
		}
	}
	s.state = state{Version: 1}
}

func (s *Store) key() ([]byte, error) {
	if s.state.Key == "" {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return nil, err
		}
		s.state.Key = hex.EncodeToString(k)
	}
	return hex.DecodeString(s.state.Key)
}

// mac hashes a domain tag plus data; the tag keeps whole and field hashes
// apart.
func mac(key []byte, tag byte, data string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte{tag})
	m.Write([]byte(data))
	return hex.EncodeToString(m.Sum(nil))
}

func fieldHash(key []byte, f identity.Field) string {
	return mac(key, 'f', f.Name+"\x00"+f.Value)
}

func (s *Store) fresh(e entry) bool {
	return s.now().Sub(time.Unix(e.T, 0)) <= s.ttl
}

func has(list []entry, h string, ok func(entry) bool) bool {
	for _, e := range list {
		if e.H == h && ok(e) {
			return true
		}
	}
	return false
}

// Lookup reports whether id is repeated and which fields are new.
func (s *Store) Lookup(id identity.Identity) Result {
	fields := id.Fields()
	allNew := func() Result {
		r := Result{}
		for _, f := range fields {
			r.NewFields = append(r.NewFields, f.Name)
		}
		return r
	}
	if !id.Determinable || id.Key() == "" || s.state.Key == "" {
		return allNew()
	}
	key, err := hex.DecodeString(s.state.Key)
	if err != nil {
		return allNew()
	}
	if has(s.state.Entries, mac(key, 'k', id.Key()), s.fresh) {
		return Result{Repeated: true}
	}
	r := Result{}
	for _, f := range fields {
		if !has(s.state.Fields, fieldHash(key, f), s.fresh) {
			r.NewFields = append(r.NewFields, f.Name)
		}
	}
	return r
}

// Record remembers id after an approval, refreshing its last-use time, drops
// expired entries and writes the file atomically. An undeterminable identity
// is ignored.
func (s *Store) Record(id identity.Identity) error {
	if !id.Determinable || id.Key() == "" {
		return nil
	}
	key, err := s.key()
	if err != nil {
		return err
	}
	now := s.now().Unix()
	upsert := func(list []entry, h string) []entry {
		kept := list[:0:0]
		for _, e := range list {
			if e.H != h && s.fresh(e) {
				kept = append(kept, e)
			}
		}
		return append(kept, entry{H: h, T: now})
	}
	s.state.Entries = upsert(s.state.Entries, mac(key, 'k', id.Key()))
	for _, f := range id.Fields() {
		s.state.Fields = upsert(s.state.Fields, fieldHash(key, f))
	}
	sort.Slice(s.state.Entries, func(i, j int) bool { return s.state.Entries[i].H < s.state.Entries[j].H })
	sort.Slice(s.state.Fields, func(i, j int) bool { return s.state.Fields[i].H < s.state.Fields[j].H })
	return s.write()
}

// write replaces the state file atomically: a 0600 temp file in the same
// directory, synced, then renamed over the target.
func (s *Store) write() error {
	data, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, FileName+".tmp-*") // created 0600
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	if werr == nil {
		werr = tmp.Sync()
	}
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(name, 0o600)
	}
	if werr == nil {
		werr = os.Rename(name, s.path())
	}
	if werr != nil {
		_ = os.Remove(name)
	}
	return werr
}
