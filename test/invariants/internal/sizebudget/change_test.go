// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package sizebudget

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return testgit.Run(t, dir, args...)
}

func TestComputeChangeSetTracksEditsMovesDeletionsAndUntracked(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("pkg/keep.go", "package pkg\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n")
	write("pkg/move.go", "package pkg\n\nfunc M() int { return 3 }\n")
	write("pkg/drop.go", "package pkg\n\nfunc D() int { return 4 }\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	// Edit line 3 of keep.go, rename move.go -> moved/move.go, delete drop.go, add untracked new.go.
	write("pkg/keep.go", "package pkg\n\nfunc A() int { return 10 }\n\nfunc B() int { return 2 }\n")
	if err := os.Remove(filepath.Join(dir, "pkg", "move.go")); err != nil {
		t.Fatal(err)
	}
	write("moved/move.go", "package moved\n\nfunc M() int { return 3 }\n")
	if err := os.Remove(filepath.Join(dir, "pkg", "drop.go")); err != nil {
		t.Fatal(err)
	}
	write("pkg/untracked.go", "package pkg\n\nfunc U() int { return 5 }\n")

	cs, err := ComputeChangeSet(dir, base, "", nil)
	if err != nil {
		t.Fatalf("ComputeChangeSet: %v", err)
	}
	if !cs.TouchesLines("pkg/keep.go", 3, 3) {
		t.Errorf("expected line 3 of pkg/keep.go touched; lines = %v", cs.Lines["pkg/keep.go"])
	}
	if cs.TouchesLines("pkg/keep.go", 5, 5) {
		t.Errorf("unexpected touch on line 5 of pkg/keep.go; lines = %v", cs.Lines["pkg/keep.go"])
	}
	if !reflect.DeepEqual(cs.Added, []string{"moved/move.go", "pkg/untracked.go"}) {
		t.Errorf("added = %v, want [moved/move.go pkg/untracked.go]", cs.Added)
	}
	if !reflect.DeepEqual(cs.Removed, []string{"pkg/drop.go", "pkg/move.go"}) {
		t.Errorf("removed = %v, want [pkg/drop.go pkg/move.go]", cs.Removed)
	}
	if !cs.TouchesDirectory("moved") || !cs.TouchesDirectory("pkg") {
		t.Errorf("expected both moved and pkg directories touched")
	}

	// Missing or invalid base must fail closed.
	if _, err := ComputeChangeSet(dir, "", "", nil); err == nil {
		t.Error("empty base should fail")
	}
	if _, err := ComputeChangeSet(dir, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", "", nil); err == nil {
		t.Error("unknown base commit should fail")
	}
}

func TestComputeChangeSetEquivalentAdditionsAcrossUntrackedStagedAndCommitted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("pkg/existing.go", "package pkg\n\nfunc Helper() int { return 1 }\n\ntype Keep struct {\n\tA int\n\tB int\n}\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	// Edit a tracked helper outside Keep's declaration and add a new file with
	// declarations starting well past line 1, plus an empty added file.
	write("pkg/existing.go", "package pkg\n\nfunc Helper() int { return 2 }\n\ntype Keep struct {\n\tA int\n\tB int\n}\n")
	addedBody := "package pkg\n\n// comment\n// comment\ntype Added struct {\n\tA int\n\tB int\n}\n\nfunc (a Added) Work() int {\n\treturn a.A + a.B\n}\n"
	write("pkg/added.go", addedBody)
	write("pkg/empty.go", "")

	check := func(label string, cs *ChangeSet) {
		t.Helper()
		if !reflect.DeepEqual(cs.Added, []string{"pkg/added.go", "pkg/empty.go"}) {
			t.Errorf("%s: Added = %v, want [pkg/added.go pkg/empty.go]", label, cs.Added)
		}
		if !cs.TouchesFile("pkg/added.go") {
			t.Errorf("%s: expected TouchesFile(pkg/added.go) = true", label)
		}
		if !cs.TouchesLines("pkg/added.go", 5, 8) {
			t.Errorf("%s: expected TouchesLines(pkg/added.go, 5, 8) = true", label)
		}
		if !cs.TouchesLines("pkg/added.go", 10, 12) {
			t.Errorf("%s: expected TouchesLines(pkg/added.go, 10, 12) = true", label)
		}
		if !cs.TouchesDirectory("pkg") {
			t.Errorf("%s: expected TouchesDirectory(pkg) = true", label)
		}
		// Tracked edit on line 3 must touch Helper but leave Keep (lines 5..8) unrelated.
		if !cs.TouchesLines("pkg/existing.go", 3, 3) {
			t.Errorf("%s: expected line 3 of pkg/existing.go touched", label)
		}
		if cs.TouchesLines("pkg/existing.go", 5, 8) {
			t.Errorf("%s: tracked edit outside Keep unexpectedly touched lines 5..8", label)
		}
		// Empty added file must not carry fabricated line-1 evidence.
		if len(cs.Lines["pkg/empty.go"]) != 0 {
			t.Errorf("%s: empty added file has fabricated lines %v", label, cs.Lines["pkg/empty.go"])
		}
	}

	// 1. Untracked working-tree addition.
	untrackedCS, err := ComputeChangeSet(dir, base, "", nil)
	if err != nil {
		t.Fatalf("ComputeChangeSet (untracked): %v", err)
	}
	if len(untrackedCS.Lines["pkg/added.go"]) != 0 {
		t.Errorf("untracked addition should not fabricate line-1 evidence, got lines=%v", untrackedCS.Lines["pkg/added.go"])
	}
	check("untracked", untrackedCS)

	// 2. Staged addition.
	runGit(t, dir, "add", ".")
	stagedCS, err := ComputeChangeSet(dir, base, "", nil)
	if err != nil {
		t.Fatalf("ComputeChangeSet (staged): %v", err)
	}
	check("staged", stagedCS)

	// 3. Committed addition.
	runGit(t, dir, "commit", "-q", "-m", "add files")
	head := runGit(t, dir, "rev-parse", "HEAD")
	committedCS, err := ComputeChangeSet(dir, base, head, nil)
	if err != nil {
		t.Fatalf("ComputeChangeSet (committed): %v", err)
	}
	check("committed", committedCS)
}

func TestComputeChangeSetHandlesCustomDiffPrefixesAndQuotedPaths(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	// Configure adversarial diff/path settings in the repository config.
	runGit(t, dir, "config", "diff.noprefix", "true")
	runGit(t, dir, "config", "diff.mnemonicPrefix", "true")
	runGit(t, dir, "config", "diff.relative", "true")
	runGit(t, dir, "config", "diff.interHunkContext", "5")
	runGit(t, dir, "config", "core.quotepath", "true")

	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("b/pkg/target.go", "package pkg\n\nfunc B() int { return 1 }\n")
	write("pkg/target.go", "package pkg\n\nfunc P() int { return 1 }\n")
	write("pkg/café.go", "package pkg\n\nfunc Cafe() int { return 1 }\n")
	write("pkg/space file.go", "package pkg\n\nfunc Space() int { return 1 }\n")
	write("pkg/split.go", "package pkg\n\nfunc One() int { return 1 }\nfunc Mid() int { return 2 }\nfunc Two() int { return 3 }\n")
	write("pkg/zz_after.go", "package pkg\n\nfunc After() int { return 1 }\n")
	write("pkg/unchanged.go", "package pkg\n\nfunc Same() int { return 1 }\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	// Edit b/pkg/target.go, pkg/café.go, pkg/space file.go, two lines separated by
	// an unchanged line in pkg/split.go (adversarial for diff.interHunkContext),
	// and a later-sorted file pkg/zz_after.go; leave pkg/target.go and pkg/unchanged.go untouched.
	write("b/pkg/target.go", "package pkg\n\nfunc B() int { return 2 }\n")
	write("pkg/café.go", "package pkg\n\nfunc Cafe() int { return 2 }\n")
	write("pkg/space file.go", "package pkg\n\nfunc Space() int { return 2 }\n")
	write("pkg/split.go", "package pkg\n\nfunc One() int { return 10 }\nfunc Mid() int { return 2 }\nfunc Two() int { return 30 }\n")
	write("pkg/zz_after.go", "package pkg\n\nfunc After() int { return 2 }\n")

	cs, err := ComputeChangeSet(dir, base, "", nil)
	if err != nil {
		t.Fatalf("ComputeChangeSet: %v", err)
	}
	for _, edited := range []string{"b/pkg/target.go", "pkg/café.go", "pkg/space file.go", "pkg/zz_after.go"} {
		if !cs.TouchesLines(edited, 3, 3) {
			t.Errorf("expected %q line 3 touched; lines=%v", edited, cs.Lines[edited])
		}
	}
	if !cs.TouchesLines("pkg/split.go", 3, 3) || !cs.TouchesLines("pkg/split.go", 5, 5) {
		t.Errorf("expected pkg/split.go lines 3 and 5 touched; lines=%v", cs.Lines["pkg/split.go"])
	}
	if cs.TouchesLines("pkg/split.go", 4, 4) {
		t.Errorf("unchanged middle line 4 of pkg/split.go should not be touched; lines=%v", cs.Lines["pkg/split.go"])
	}
	for _, untouched := range []string{"pkg/target.go", "pkg/unchanged.go"} {
		if cs.TouchesFile(untouched) || cs.TouchesLines(untouched, 1, 10) {
			t.Errorf("unchanged control %q was misattributed as touched; lines=%v", untouched, cs.Lines[untouched])
		}
	}

	// Verify C-quoted paths, trailing-tab space paths, fused context lines, and
	// in-hunk "+++ b/..." body lines cannot drop or misattribute spans.
	rawDiff := strings.Join([]string{
		`diff --git "a/pkg/caf\303\251.go" "b/pkg/caf\303\251.go"`,
		`--- "a/pkg/caf\303\251.go"`,
		`+++ "b/pkg/caf\303\251.go"`,
		`@@ -3,0 +4,2 @@`,
		`+++ b/pkg/unchanged.go`,
		`+@@ -1,1 +1,1 @@`,
		`diff --git "a/pkg/a\"b\\c.go" "b/pkg/a\"b\\c.go"`,
		`--- "a/pkg/a\"b\\c.go"`,
		`+++ "b/pkg/a\"b\\c.go"`,
		`@@ -1,3 +1,3 @@`,
		`-old1`,
		`+new1`,
		` unchanged2`,
		`-old3`,
		`+new3`,
		"diff --git a/pkg/space file.go b/pkg/space file.go",
		"--- a/pkg/space file.go\t",
		"+++ b/pkg/space file.go\t",
		`@@ -1,1 +9,1 @@`,
		`-old`,
		`+new`,
		``,
	}, "\n")
	parsed := map[string][]int{}
	parseUnifiedDiffLines([]byte(rawDiff), parsed)
	if !reflect.DeepEqual(parsed["pkg/café.go"], []int{4, 5}) {
		t.Errorf("quoted octal path lines = %v, want [4 5]", parsed["pkg/café.go"])
	}
	if !reflect.DeepEqual(parsed[`pkg/a"b\c.go`], []int{1, 3}) {
		t.Errorf("fused hunk lines = %v, want [1 3]", parsed[`pkg/a"b\c.go`])
	}
	if !reflect.DeepEqual(parsed["pkg/space file.go"], []int{9}) {
		t.Errorf("trailing-tab space path lines = %v, want [9]", parsed["pkg/space file.go"])
	}
	if len(parsed["pkg/unchanged.go"]) != 0 {
		t.Errorf("in-hunk body line hijacked header: unchanged lines = %v", parsed["pkg/unchanged.go"])
	}
}

func TestBasePolicyDistinguishesAbsentPolicyFromLookupFailure(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("pkg/a.go", "package pkg\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "before policy")
	beforePolicy := runGit(t, dir, "rev-parse", "HEAD")

	const policyRel = "test/invariants/budgets.yaml"
	write(policyRel, "limits:\n  files: {warn: 10, limit: 20}\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "add policy")
	withPolicy := runGit(t, dir, "rev-parse", "HEAD")

	decode := func(raw []byte) (Policy, error) {
		return Policy{Limits: map[string]Limit{"files": {Warn: 10, Limit: 20}}}, nil
	}

	// 1. Present policy at valid commit succeeds with ok=true.
	got, ok, note, err := BasePolicy(dir, withPolicy, policyRel, decode)
	if err != nil || !ok || note != "" || got.Limits["files"].Limit != 20 {
		t.Fatalf("present policy = (%+v, ok=%v, note=%q, err=%v)", got, ok, note, err)
	}

	// 2. Genuine policy introduction: valid commit where policy path is absent returns ok=false, err=nil.
	_, ok, note, err = BasePolicy(dir, beforePolicy, policyRel, decode)
	if err != nil || ok || note == "" {
		t.Fatalf("absent policy = (ok=%v, note=%q, err=%v), want ok=false with non-empty note and nil err", ok, note, err)
	}

	// 3. Invalid base revision must fail closed as an error, never as an absent policy.
	if _, ok, _, err := BasePolicy(dir, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", policyRel, decode); err == nil || ok {
		t.Fatalf("invalid base rev = (ok=%v, err=%v), want error", ok, err)
	}

	// 4. Non-repository directory must fail closed as an error, never as an absent policy.
	nonRepo := t.TempDir()
	if _, ok, _, err := BasePolicy(nonRepo, withPolicy, policyRel, decode); err == nil || ok {
		t.Fatalf("non-repo root = (ok=%v, err=%v), want error", ok, err)
	}
}

func TestComputeChangeSetIsolatedFromInheritedGitEnv(t *testing.T) {
	write := func(t *testing.T, dir, rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runExercise := func(t *testing.T, dir string) *ChangeSet {
		t.Helper()
		runGit(t, dir, "init", "-q")
		write(t, dir, "pkg/a.go", "package pkg\n\nfunc A() int { return 1 }\n")
		runGit(t, dir, "add", ".")
		runGit(t, dir, "commit", "-q", "-m", "base")
		base := runGit(t, dir, "rev-parse", "HEAD")
		write(t, dir, "pkg/a.go", "package pkg\n\nfunc A() int { return 2 }\n")
		write(t, dir, "pkg/new.go", "package pkg\n\nfunc N() int { return 3 }\n")
		cs, err := ComputeChangeSet(dir, base, "", nil)
		if err != nil {
			t.Fatalf("ComputeChangeSet: %v", err)
		}
		return cs
	}

	// Clean no-override control.
	controlCS := runExercise(t, t.TempDir())

	for _, tc := range []struct {
		name  string
		apply func(t *testing.T, foreign string)
	}{
		{
			name: "index-only override",
			apply: func(t *testing.T, foreign string) {
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
			},
		},
		{
			name: "full override",
			apply: func(t *testing.T, foreign string) {
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			foreign := t.TempDir()
			runGit(t, foreign, "init", "-q")
			write(t, foreign, "foreign.go", "package foreign\n")
			runGit(t, foreign, "add", ".")
			runGit(t, foreign, "commit", "-q", "-m", "foreign")
			beforeCommits := runGit(t, foreign, "rev-list", "--all")
			beforeRefs := runGit(t, foreign, "show-ref")
			beforeIndex := runGit(t, foreign, "ls-files", "--stage")

			tc.apply(t, foreign)

			got := runExercise(t, t.TempDir())
			if !reflect.DeepEqual(got.Lines, controlCS.Lines) || !reflect.DeepEqual(got.Added, controlCS.Added) || !reflect.DeepEqual(got.Removed, controlCS.Removed) {
				t.Fatalf("isolated ChangeSet differs from clean control:\ngot:  lines=%v added=%v removed=%v\nwant: lines=%v added=%v removed=%v",
					got.Lines, got.Added, got.Removed, controlCS.Lines, controlCS.Added, controlCS.Removed)
			}
			if got := runGit(t, foreign, "rev-list", "--all"); got != beforeCommits {
				t.Errorf("foreign commits changed: got %q, want %q", got, beforeCommits)
			}
			if got := runGit(t, foreign, "show-ref"); got != beforeRefs {
				t.Errorf("foreign refs changed: got %q, want %q", got, beforeRefs)
			}
			if got := runGit(t, foreign, "ls-files", "--stage"); got != beforeIndex {
				t.Errorf("foreign index changed: got %q, want %q", got, beforeIndex)
			}
			if raw, err := os.ReadFile(filepath.Join(foreign, "foreign.go")); err != nil || strings.TrimSpace(string(raw)) != "package foreign" {
				t.Errorf("foreign working file changed: err=%v body=%q", err, string(raw))
			}
		})
	}
}
