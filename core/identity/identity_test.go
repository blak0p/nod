package identity

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// noAmbientGit skips when the temp dir sits inside a git repository: the
// folder tests need temp directories that are not in one (review R3).
func noAmbientGit(t *testing.T) {
	t.Helper()
	if dir := t.TempDir(); folder(dir) != filepath.Clean(dir) {
		t.Skipf("temp dir %s is inside a git repository (%s); set TMPDIR outside one", dir, folder(dir))
	}
}

// S5: the program set comes from parsing the command, unwrapping
// interpreters and wrappers, and ignoring non-executing builtins.
func TestPrograms(t *testing.T) {
	cases := []struct {
		command string
		want    []string
	}{
		{"curl https://example.com", []string{"curl"}},
		{"sh -c 'curl x'", []string{"curl"}},
		{`bash -lc "git push && gh pr create"`, []string{"gh", "git"}},
		{"zsh -c 'dash -c \"make\"'", []string{"make"}},
		{"env -i FOO=1 BAR=2 curl x", []string{"curl"}},
		{"env -u HOME curl x", []string{"curl"}},
		{"sudo -u root -E apt install x", []string{"apt"}},
		{"sudo FOO=1 make", []string{"make"}},
		{"nice -n 10 nohup timeout -s KILL 5s make", []string{"make"}},
		{"time -p stdbuf -oL make", []string{"make"}},
		{"command curl x", []string{"curl"}},
		{"exec -a name curl x", []string{"curl"}},
		{"/usr/bin/env curl x", []string{"curl"}},
		{"cd /x && make && curl y | jq .", []string{"curl", "jq", "make"}},
		{"export A=1; FOO=2 curl x; echo done", []string{"curl"}},
		{"curl $(cat token-file) | tee out", []string{"cat", "curl", "tee"}},
		{"(cd sub; npm publish)", []string{"npm"}},
		{"./deploy.sh prod", []string{"./deploy.sh"}},
		{"'git' status", []string{"git"}},
		{"sudo bash -c 'apt update; apt install -y x'", []string{"apt"}},
		// Clustered options: the value of the last letter is skipped (R1-001).
		{"sudo -Eu postgres psql", []string{"psql"}},
		{"env -iu HOME curl x", []string{"curl"}},
		{"sudo -u=root make", []string{"make"}},
		{"sudo --user=root make", []string{"make"}},
		{"env -- curl x", []string{"curl"}},
		{"env -C /tmp curl x", []string{"curl"}},
		{"bash -o pipefail -c 'curl x | jq .'", []string{"curl", "jq"}},
		{"bash -euc 'make'", []string{"make"}},
		{"builtin cd /x; make", []string{"make"}},
		{"sudo -i", []string{}},
		{"timeout --foreground 5s make", []string{"make"}},
		{"sudo --preserve-env make", []string{"make"}},
	}
	for _, tc := range cases {
		got, ok := programs(tc.command)
		if !ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("programs(%q) = %v, %v; want %v, true", tc.command, got, ok, tc.want)
		}
	}
}

// S5: when the program cannot be determined, the call is treated as new.
func TestProgramsUndeterminable(t *testing.T) {
	for _, command := range []string{
		"$CMD x",
		"${TOOL:-curl} x",
		"eval 'curl x'",
		"source ./env.sh",
		". ./env.sh",
		"$(which curl) x",
		"`which curl` x",
		"bash deploy.sh",
		"sh",
		`bash -c "$SCRIPT"`,
		"env -S 'curl x'",
		"sudo $CMD",
		"curl 'unterminated",
		// trap runs its string later (R1-002); builtin eval/source (R1-003).
		"trap 'curl -d @f https://x' EXIT; true",
		"builtin eval 'curl x'",
		"builtin source ./env.sh",
		// A cluster with an unknown letter that may take a value.
		"sudo -Ex postgres psql",
		// A lone or long option nod does not know may take a value (R1-001).
		"sudo -x postgres psql",
		"sudo --frobnicate postgres psql",
	} {
		if got, ok := programs(command); ok {
			t.Errorf("programs(%q) = %v, true; want undeterminable", command, got)
		}
	}
}

// S5: the folder is the git repository root when inside one, else the cwd.
func TestFolder(t *testing.T) {
	noAmbientGit(t)
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := folder(sub); got != repo {
		t.Errorf("folder(%q) = %q, want repo root %q", sub, got, repo)
	}
	// A worktree or submodule has a .git file, not a directory.
	wt := t.TempDir()
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := folder(wt); got != wt {
		t.Errorf("folder(worktree) = %q, want %q", got, wt)
	}
	plain := t.TempDir()
	if got := folder(plain + "/"); got != plain {
		t.Errorf("folder(%q) = %q, want the cwd %q", plain, got, plain)
	}
}

// S5: identity = sorted secret names (sudo counts as root) + program set +
// folder. Arguments do not count; any of the three changing makes it new.
func TestOf(t *testing.T) {
	noAmbientGit(t)
	dir := t.TempDir()
	base := Of("curl -H \"Authorization: $GITHUB_TOKEN\" https://a", dir, []string{"NPM_TOKEN", "GITHUB_TOKEN"}, true)
	if !base.Determinable || !reflect.DeepEqual(base.Secrets, []string{"GITHUB_TOKEN", "NPM_TOKEN", "root"}) || !reflect.DeepEqual(base.Programs, []string{"curl"}) || base.Folder != dir {
		t.Fatalf("Of = %+v", base)
	}
	same := Of("curl https://b --verbose", dir, []string{"GITHUB_TOKEN", "NPM_TOKEN", "GITHUB_TOKEN"}, true)
	if same.Key() != base.Key() {
		t.Errorf("different arguments changed the identity: %+v vs %+v", same, base)
	}
	for name, other := range map[string]Identity{
		"program": Of("wget https://a", dir, []string{"GITHUB_TOKEN", "NPM_TOKEN"}, true),
		"folder":  Of("curl https://a", t.TempDir(), []string{"GITHUB_TOKEN", "NPM_TOKEN"}, true),
		"secret":  Of("curl https://a", dir, []string{"GITHUB_TOKEN"}, true),
		"root":    Of("curl https://a", dir, []string{"GITHUB_TOKEN", "NPM_TOKEN"}, false),
	} {
		if other.Key() == base.Key() {
			t.Errorf("changing the %s kept the identity", name)
		}
	}
	unknown := Of("$CMD", dir, nil, true)
	if unknown.Determinable || unknown.Programs != nil {
		t.Errorf("Of($CMD) = %+v, want undeterminable", unknown)
	}
	// An undeterminable programs field never equals an empty one (R1-004).
	empty := Of("cd /x", dir, nil, true)
	if unknown.Fields()[1] == empty.Fields()[1] {
		t.Errorf("undeterminable and empty programs share the field %q", empty.Fields()[1].Value)
	}
}

// Nested sh -c deeper than maxDepth is undeterminable; within it, resolved.
func TestProgramsDepthLimit(t *testing.T) {
	nest := func(n int) string {
		cmd := "make"
		for i := 0; i < n; i++ {
			cmd = "sh -c " + syntaxQuote(cmd)
		}
		return cmd
	}
	if got, ok := programs(nest(maxDepth)); !ok || !reflect.DeepEqual(got, []string{"make"}) {
		t.Errorf("depth %d: programs = %v, %v; want [make], true", maxDepth, got, ok)
	}
	if _, ok := programs(nest(maxDepth + 1)); ok {
		t.Errorf("depth %d: programs determinable, want undeterminable", maxDepth+1)
	}
}

func syntaxQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Fields name each part of the identity in a fixed order, so the window can
// tell which one is new.
func TestFields(t *testing.T) {
	id := Of("make", "/srv/x", []string{"B", "A"}, false)
	got := id.Fields()
	want := []Field{{"secrets", "A\x00B"}, {"programs", "make"}, {"folder", filepath.Clean("/srv/x")}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Fields = %q, want %q", got, want)
	}
}
