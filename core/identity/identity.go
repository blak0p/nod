// Package identity decides what makes two approval requests "the same": the
// secret names (sudo counts as root), the set of programs the command runs,
// and the folder it runs in (the git repository root when inside one).
// Arguments do not count. A command whose programs cannot be determined has
// no identity and is always treated as new.
package identity

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// RootSecret is the name sudo contributes to the secret set.
const RootSecret = "root"

// Identity is what an approval is remembered by.
type Identity struct {
	// Secrets are the sorted, unique secret names, with RootSecret for sudo.
	Secrets []string
	// Programs are the sorted, unique programs the command runs; nil when
	// Determinable is false.
	Programs []string
	// Folder is the git repository root holding the cwd, else the cwd.
	Folder string
	// Determinable is false when nod could not tell which programs run
	// ($VAR or $(…) as the command, eval, source, a script file): such a
	// request is always new.
	Determinable bool
}

// Field is one named part of an identity, canonically encoded.
type Field struct {
	Name  string
	Value string
}

// Of computes the identity of a request.
func Of(command, cwd string, secretNames []string, sudo bool) Identity {
	set := map[string]struct{}{}
	for _, n := range secretNames {
		set[n] = struct{}{}
	}
	if sudo {
		set[RootSecret] = struct{}{}
	}
	id := Identity{Secrets: sortedKeys(set), Folder: folder(cwd)}
	id.Programs, id.Determinable = programs(command)
	if !id.Determinable {
		id.Programs = nil
	}
	return id
}

// undeterminedPrograms is the programs field of an undeterminable identity: a
// lone NUL, which no real program list (empty included) can join to.
const undeterminedPrograms = "\x00"

func (id Identity) programsField() string {
	if !id.Determinable {
		return undeterminedPrograms
	}
	return strings.Join(id.Programs, "\x00")
}

// Fields returns the parts in fixed order: secrets, programs, folder. Lists
// are joined with NUL, which no name or program can contain.
func (id Identity) Fields() []Field {
	return []Field{
		{"secrets", strings.Join(id.Secrets, "\x00")},
		{"programs", id.programsField()},
		{"folder", id.Folder},
	}
}

// Key is the canonical encoding of the whole identity. Each field is length
// prefixed so no two identities share a key. An undeterminable identity has
// an empty key: it never matches anything.
func (id Identity) Key() string {
	if !id.Determinable {
		return ""
	}
	var b strings.Builder
	for _, f := range id.Fields() {
		b.WriteString(f.Name)
		b.WriteByte('=')
		b.WriteString(itoa(len(f.Value)))
		b.WriteByte(':')
		b.WriteString(f.Value)
		b.WriteByte('\n')
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for ; n > 0; n /= 10 {
		d = append([]byte{byte('0' + n%10)}, d...)
	}
	return string(d)
}

// folder returns the nearest ancestor of cwd (itself included) holding a
// .git entry (a directory, or the file of a worktree or submodule), else the
// cleaned cwd.
func folder(cwd string) string {
	cwd = filepath.Clean(cwd)
	for dir := cwd; ; {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return cwd
		}
		dir = parent
	}
}

// programs parses command as a POSIX/bash script and returns the sorted set
// of programs it runs, or false when they cannot be determined.
func programs(command string) ([]string, bool) {
	set := map[string]struct{}{}
	if !collect(command, set, 0) {
		return nil, false
	}
	return sortedKeys(set), true
}

// maxDepth bounds nested sh -c unwrapping.
const maxDepth = 8

func collect(script string, set map[string]struct{}, depth int) bool {
	if depth > maxDepth {
		return false
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(script), "")
	if err != nil {
		return false
	}
	ok := true
	syntax.Walk(file, func(node syntax.Node) bool {
		if !ok {
			return false
		}
		if call, isCall := node.(*syntax.CallExpr); isCall && len(call.Args) > 0 {
			ok = collectCall(call.Args, set, depth)
		}
		return ok
	})
	return ok
}

// ignored builtins run no other program.
var ignored = map[string]bool{
	"cd": true, "export": true, "unset": true, "set": true, "shift": true,
	"alias": true, "unalias": true, "local": true, "readonly": true,
	"declare": true, "typeset": true, "pushd": true, "popd": true,
	"umask": true, "wait": true, "true": true, "false": true, ":": true,
	"[": true, "[[": true, "test": true, "echo": true, "printf": true,
	"read": true, "return": true, "exit": true, "break": true,
	"continue": true, "type": true, "hash": true,
	"ulimit": true, "shopt": true, "let": true,
}

// opaque runs code nod cannot read.
// trap runs its string argument later, on a signal or at exit.
var opaque = map[string]bool{"eval": true, "source": true, ".": true, "trap": true}

// flagLetters lists, per wrapper, the short options that take no value; a
// cluster ("-Eu") is readable only when every letter is known.
var flagLetters = map[string]string{
	"env": "i0v", "sudo": "AbEeHiKklnPSsVv", "time": "pvaq",
	"timeout": "v", "exec": "cl", "command": "pvV",
}

// longFlags lists, per wrapper, the long options that take no value.
var longFlags = map[string]map[string]bool{
	"env":     {"--ignore-environment": true, "--null": true},
	"sudo":    {"--preserve-env": true, "--login": true, "--shell": true, "--non-interactive": true, "--stdin": true, "--askpass": true, "--background": true, "--edit": true, "--reset-timestamp": true},
	"timeout": {"--foreground": true, "--preserve-status": true, "--verbose": true},
	"time":    {"--portability": true, "--verbose": true, "--append": true, "--quiet": true},
}

// optionTakesNext reports whether option a of wrapper name consumes the next
// argument as its value, and false for known when a is a short-option
// cluster with a letter nod does not know (it might take a value, so the
// program cannot be told apart from that value).
func optionTakesNext(name, a string, opts map[string]bool) (takesNext, known bool) {
	if strings.HasPrefix(a, "--") {
		long, _, inline := strings.Cut(a, "=")
		switch {
		case opts[long]:
			return !inline, true
		case longFlags[name][long]:
			return false, true
		}
		return false, false // unknown: it may take a value
	}
	if name == "nice" && strings.Trim(a[1:], "0123456789") == "" {
		return false, true // nice -10
	}
	for i := 1; i < len(a); i++ {
		letter := a[i : i+1]
		switch {
		case opts["-"+letter]:
			// The value is the rest of the cluster, or the next argument.
			return i == len(a)-1, true
		case strings.Contains(flagLetters[name], letter):
		default:
			return false, false
		}
	}
	return false, true
}

// shells are unwrapped through their -c script.
var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true}

// wrapperArgs lists, per wrapper, the options that take a separate value.
var wrapperArgs = map[string]map[string]bool{
	"env":     {"-u": true, "--unset": true, "-C": true, "--chdir": true},
	"sudo":    {"-u": true, "-g": true, "-C": true, "-D": true, "-h": true, "-p": true, "-r": true, "-t": true, "-T": true, "-U": true, "--user": true, "--group": true, "--chdir": true, "--prompt": true, "--host": true},
	"nice":    {"-n": true, "--adjustment": true},
	"nohup":   {},
	"timeout": {"-s": true, "--signal": true, "-k": true, "--kill-after": true},
	"time":    {"-f": true, "--format": true, "-o": true, "--output": true},
	"command": {},
	"exec":    {"-a": true},
	"builtin": {},
	"stdbuf":  {"-i": true, "-o": true, "-e": true, "--input": true, "--output": true, "--error": true},
}

// collectCall adds the programs of one simple command.
func collectCall(args []*syntax.Word, set map[string]struct{}, depth int) bool {
	for len(args) > 0 {
		word, isLit := literal(args[0])
		if !isLit {
			return false // $VAR, $(…) or `…` as the command
		}
		name := path.Base(word)
		switch {
		case ignored[word]:
			return true
		case opaque[word]:
			return false
		case shells[name]:
			return collectShell(args[1:], set, depth)
		}
		opts, isWrapper := wrapperArgs[name]
		if !isWrapper {
			set[word] = struct{}{}
			return true
		}
		args = args[1:]
		for len(args) > 0 {
			a, isLit := literal(args[0])
			if !isLit {
				return false
			}
			if a == "--" {
				args = args[1:]
				break
			}
			if name == "env" && (a == "-S" || strings.HasPrefix(a, "--split-string") || strings.HasPrefix(a, "-S")) {
				return false
			}
			if strings.HasPrefix(a, "-") && len(a) > 1 {
				args = args[1:]
				takesNext, known := optionTakesNext(name, a, opts)
				if !known {
					return false
				}
				if takesNext && len(args) > 0 {
					args = args[1:]
				}
				continue
			}
			if (name == "env" || name == "sudo") && isAssignment(a) {
				args = args[1:]
				continue
			}
			break
		}
		if name == "timeout" && len(args) > 0 {
			args = args[1:] // the duration
		}
		if len(args) == 0 {
			return true // a bare wrapper runs nothing more
		}
	}
	return true
}

// collectShell unwraps sh/bash/zsh/dash: only an inline -c script nod can
// read is determinable; a script file or stdin is not.
func collectShell(args []*syntax.Word, set map[string]struct{}, depth int) bool {
	for len(args) > 0 {
		a, isLit := literal(args[0])
		if !isLit || !strings.HasPrefix(a, "-") || a == "-" || a == "--" {
			return false
		}
		args = args[1:]
		if !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
			if len(args) == 0 {
				return false
			}
			script, isLit := literal(args[0])
			if !isLit {
				return false
			}
			return collect(script, set, depth+1)
		}
		if a == "-o" || a == "+o" || a == "-O" || a == "+O" {
			if len(args) > 0 {
				args = args[1:]
			}
		}
	}
	return false
}

func isAssignment(a string) bool {
	i := strings.IndexByte(a, '=')
	if i <= 0 {
		return false
	}
	for j, r := range a[:i] {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || j > 0 && r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// literal returns the value of a word made only of literal text and quotes.
func literal(w *syntax.Word) (string, bool) {
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(unescape(p.Value))
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				lit, isLit := inner.(*syntax.Lit)
				if !isLit {
					return "", false
				}
				b.WriteString(unescapeDouble(lit.Value))
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// unescape removes the backslashes of an unquoted literal.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// unescapeDouble removes the backslashes that escape inside double quotes.
func unescapeDouble(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\\n", s[i+1]) >= 0 {
			i++
			if s[i] == '\n' {
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func sortedKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
