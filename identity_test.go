package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func initIdentityRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	return dir
}

func scanIdentityDir(t *testing.T, dir string) *engine.Report {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestFindingIdentityStability(t *testing.T) {
	baseFile := `package sample

import "testing"

func TestWeak(t *testing.T) {
	items := []int{}
	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}

func TestUnrelated(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("bad")
	}
}
`
	editedFile := `package sample

import "testing"



func TestWeak(t *testing.T) {
	items := []int{}

	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}

func TestUnrelatedRenamed(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("bad")
	}
}
`
	changedExprFile := `package sample

import "testing"

func TestWeak(t *testing.T) {
	if 1 == 1 {
		t.Log("changed")
	}
}
`

	scanIDs := func(src string) map[string]string {
		dir := initIdentityRepo(t, map[string]string{"sample_test.go": src})
		rep := scanIdentityDir(t, dir)
		out := map[string]string{}
		for _, g := range rep.Groups {
			if g.Test != "TestWeak" {
				continue
			}
			for _, f := range g.Findings {
				out[f.Rule.ID] = f.ID
			}
		}
		return out
	}

	baseIDs := scanIDs(baseFile)
	if len(baseIDs) == 0 {
		t.Fatal("expected findings on TestWeak")
	}
	editedIDs := scanIDs(editedFile)
	if len(editedIDs) != len(baseIDs) {
		t.Fatalf("edited findings count = %d, want %d", len(editedIDs), len(baseIDs))
	}
	for ruleID, id := range baseIDs {
		if editedIDs[ruleID] != id {
			t.Fatalf("rule %s identity changed across blank line/reformat/unrelated rename: %s -> %s", ruleID, id, editedIDs[ruleID])
		}
	}

	// Changing the checked expression changes the finding set/identity.
	changedIDs := scanIDs(changedExprFile)
	for ruleID, id := range changedIDs {
		if baseIDs[ruleID] == id {
			t.Fatalf("rule %s kept identical ID %s after checked expression changed", ruleID, id)
		}
	}

	// Duplicate bindings in one declaration must produce unique IDs in source order.
	dupFile := `package sample

import "testing"

func TestDup(t *testing.T) {
	if true {
		if 1 == 1 {
			t.Log("a")
		}
	}
	if true {
		if 1 == 1 {
			t.Log("b")
		}
	}
}
`
	dupDir := initIdentityRepo(t, map[string]string{"dup_test.go": dupFile})
	dupRep := scanIdentityDir(t, dupDir)
	seen := map[string]bool{}
	for _, g := range dupRep.Groups {
		for _, f := range g.Findings {
			if seen[f.ID] {
				t.Fatalf("duplicate finding ID %s in report", f.ID)
			}
			seen[f.ID] = true
		}
	}
}
