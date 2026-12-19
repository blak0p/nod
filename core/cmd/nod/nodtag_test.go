package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestProductionBuildHasNoFakeWindowAndNoWorkflowSetsTheTag(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil || strings.Contains(string(out), "internal/testguard") {
		t.Fatalf("production deps include testguard (%v):\n%s", err, out)
	}
	out, _ = exec.Command("go", "list", "-deps", "-tags", "nodtestwindow", ".").CombinedOutput()
	if !strings.Contains(string(out), "internal/testguard") {
		t.Fatal("tagged build must carry the fake window")
	}
	for _, g := range []string{"../../../.github/workflows/*", "../../../scripts/*", "../../../install.sh", "../../../install.ps1"} {
		files, _ := filepath.Glob(g)
		if len(files) == 0 {
			t.Errorf("glob %s matched no file", g)
		}
		for _, f := range files {
			if b, _ := os.ReadFile(f); strings.Contains(string(b), "nodtestwindow") {
				t.Errorf("%s mentions nodtestwindow", f)
			}
		}
	}
}
