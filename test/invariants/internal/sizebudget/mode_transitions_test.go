// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package sizebudget

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestComputeChangeSetExcludesSymlinksAndTracksModeTransitions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outside := t.TempDir()
	runGit(t, dir, "init", "-q")

	writeFile := func(baseDir, rel string, data []byte, perm os.FileMode) {
		t.Helper()
		full := filepath.Join(baseDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, perm); err != nil {
			t.Fatal(err)
		}
	}
	replaceSymlink := func(rel, target string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		_ = os.Remove(full)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Fatal(err)
		}
	}

	// Synthetic outside targets (strictly inside t.TempDir()).
	writeFile(outside, "base.go", []byte("package out\n// base\n"), 0o600)
	writeFile(outside, "next.go", []byte("package out\n// next\n"), 0o600)

	// Base commit: suppressed Go diff, regular controls, in-root/outside/dangling links,
	// symlink->regular and regular->symlink transition paths, executable Go file, and
	// a filename with spaces & non-ASCII UTF-8 bytes.
	writeFile(dir, ".gitattributes", []byte("*.go -diff\n"), 0o644)
	writeFile(dir, "pkg/inroot_target.go", []byte("package pkg\nfunc InRoot() int { return 1 }\n"), 0o644)
	writeFile(dir, "pkg/exec_mod.go", []byte("package pkg\nfunc Exec() int { return 1 }\n"), 0o755)
	writeFile(dir, "pkg/reg_to_link.go", []byte("package pkg\nfunc Drop() int { return 1 }\n"), 0o644)
	writeFile(dir, "pkg/space café.go", []byte("package pkg\nfunc Space() int { return 1 }\n"), 0o644)
	replaceSymlink("pkg/inroot_link.go", "inroot_target.go")
	replaceSymlink("pkg/outside_link.go", filepath.Join(outside, "base.go"))
	replaceSymlink("pkg/dangling_link.go", "missing_base.go")
	replaceSymlink("pkg/link_to_reg.go", "inroot_target.go")
	replaceSymlink("pkg/link_to_exec.go", "inroot_target.go")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	// Apply transitions and edits.
	replaceSymlink("pkg/inroot_link.go", "exec_mod.go")
	replaceSymlink("pkg/outside_link.go", filepath.Join(outside, "next.go"))
	replaceSymlink("pkg/dangling_link.go", "missing_next.go")
	replaceSymlink("pkg/untracked_link.go", "inroot_target.go")

	_ = os.Remove(filepath.Join(dir, "pkg/link_to_reg.go"))
	writeFile(dir, "pkg/link_to_reg.go", []byte("package pkg\n\ntype Wide struct {\n\tA, B, C int\n}\n"), 0o644)
	_ = os.Remove(filepath.Join(dir, "pkg/link_to_exec.go"))
	writeFile(dir, "pkg/link_to_exec.go", []byte("package pkg\n\nfunc NewlyExec() int { return 2 }\n"), 0o755)
	replaceSymlink("pkg/reg_to_link.go", "inroot_target.go")

	writeFile(dir, "pkg/exec_mod.go", []byte("package pkg\nfunc Exec() int { return 2 }\n"), 0o755)
	writeFile(dir, "pkg/space café.go", []byte("package pkg\nfunc Space() int { return 2 }\n"), 0o644)

	check := func(label, head string) {
		t.Helper()
		cs, err := ComputeChangeSet(dir, base, head, nil)
		if err != nil {
			t.Fatalf("%s: ComputeChangeSet: %v", label, err)
		}
		for _, link := range []string{"pkg/inroot_link.go", "pkg/outside_link.go", "pkg/dangling_link.go", "pkg/untracked_link.go"} {
			if cs.TouchesFile(link) || len(cs.Lines[link]) != 0 || slices.Contains(cs.Added, link) || slices.Contains(cs.Removed, link) {
				t.Errorf("%s: symlink %q leaked into changeset: added=%v removed=%v lines=%v", label, link, cs.Added, cs.Removed, cs.Lines[link])
			}
			ok, err := isValidTextPair(dir, base, head, link)
			if err != nil || ok {
				t.Errorf("%s: isValidTextPair(%q) = (%v, %v), want (false, nil)", label, link, ok, err)
			}
		}
		for _, added := range []string{"pkg/link_to_reg.go", "pkg/link_to_exec.go"} {
			if !slices.Contains(cs.Added, added) || !cs.TouchesFile(added) || !cs.TouchesLines(added, 3, 5) {
				t.Errorf("%s: type-change %q missing from Added/span coverage: added=%v lines=%v", label, added, cs.Added, cs.Lines[added])
			}
			if ok, err := isValidTextPair(dir, base, head, added); err != nil || ok {
				t.Errorf("%s: isValidTextPair(%q) = (%v, %v), want (false, nil) for symlink->regular pair", label, added, ok, err)
			}
		}
		if !slices.Contains(cs.Removed, "pkg/reg_to_link.go") || len(cs.Lines["pkg/reg_to_link.go"]) != 0 {
			t.Errorf("%s: regular->symlink transition wrong: removed=%v lines=%v", label, cs.Removed, cs.Lines["pkg/reg_to_link.go"])
		}
		if ok, err := isValidTextPair(dir, base, head, "pkg/reg_to_link.go"); err != nil || ok {
			t.Errorf("%s: isValidTextPair(reg_to_link) = (%v, %v), want (false, nil) for regular->symlink pair", label, ok, err)
		}
		if ok, err := isValidTextPair(dir, base, head, "pkg/exec_mod.go"); err != nil || !ok {
			t.Errorf("%s: isValidTextPair(exec_mod) = (%v, %v), want (true, nil) for regular->regular pair", label, ok, err)
		}
		if !cs.TouchesDirectory("pkg") {
			t.Errorf("%s: expected pkg directory touched by type transitions", label)
		}
		if !cs.TouchesLines("pkg/exec_mod.go", 2, 2) {
			t.Errorf("%s: executable regular Go edit not attributed: lines=%v", label, cs.Lines["pkg/exec_mod.go"])
		}
		if !cs.TouchesLines("pkg/space café.go", 2, 2) {
			t.Errorf("%s: space/UTF-8 path edit not attributed: lines=%v", label, cs.Lines["pkg/space café.go"])
		}
	}

	check("working-tree", "")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "transitions")
	head := runGit(t, dir, "rev-parse", "HEAD")
	check("committed", head)
}

func TestTextPairEncodingsSideControlsAndRegularErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	writeBytes := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeBytes(".gitattributes", []byte("*.go -diff\n"))
	writeBytes("pkg/utf8.go", []byte("package pkg\n// café\nfunc U() int { return 1 }\n"))
	writeBytes("pkg/bad_base.go", []byte{0xff, 0xfe, 'a', '\n'})
	writeBytes("pkg/bad_target.go", []byte("package pkg\nfunc B() int { return 1 }\n"))
	writeBytes("pkg/side.go", []byte("package pkg\nfunc S() int {\n\treturn 1\n}\n"))
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	writeBytes("pkg/utf8.go", []byte("package pkg\n// café\nfunc U() int { return 2 }\n// naïve\n"))
	writeBytes("pkg/bad_base.go", []byte("package pkg\nfunc Ok() {}\n"))
	writeBytes("pkg/bad_target.go", []byte{0xff, 0xfe, 'b', '\n'})
	writeBytes("pkg/side.go", []byte("package pkg\nfunc S() int {\n\treturn 2\n}\n"))
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "head")
	head := runGit(t, dir, "rev-parse", "HEAD")

	// Diverge working tree on pkg/side.go (edit line 2 instead of line 3).
	writeBytes("pkg/side.go", []byte("package pkg\n// worktree\nfunc S() int {\n\treturn 1\n}\n"))

	csComm, err := ComputeChangeSet(dir, base, head, nil)
	if err != nil {
		t.Fatalf("committed ComputeChangeSet: %v", err)
	}
	if !csComm.TouchesLines("pkg/utf8.go", 3, 3) || !csComm.TouchesLines("pkg/utf8.go", 4, 4) || csComm.TouchesLines("pkg/utf8.go", 1, 2) {
		t.Errorf("committed utf8.go lines=%v, want exact {3, 4} excluding {1, 2}", csComm.Lines["pkg/utf8.go"])
	}
	if csComm.TouchesFile("pkg/bad_base.go") || csComm.TouchesFile("pkg/bad_target.go") {
		t.Errorf("committed invalid UTF-8 sides should be skipped: lines=%v", csComm.Lines)
	}
	if !csComm.TouchesLines("pkg/side.go", 3, 3) || csComm.TouchesLines("pkg/side.go", 2, 2) {
		t.Errorf("committed side.go read working tree instead of HEAD: lines=%v", csComm.Lines["pkg/side.go"])
	}

	csWork, err := ComputeChangeSet(dir, base, "", nil)
	if err != nil {
		t.Fatalf("working ComputeChangeSet: %v", err)
	}
	if !csWork.TouchesLines("pkg/side.go", 2, 2) || csWork.TouchesLines("pkg/side.go", 3, 3) {
		t.Errorf("working side.go did not reflect worktree: lines=%v", csWork.Lines["pkg/side.go"])
	}

	// Symlinked parent directory inside root is rejected without dereferencing.
	if err := os.Symlink("pkg", filepath.Join(dir, "pkg_alias")); err != nil {
		t.Fatal(err)
	}
	if ok, err := isRegularWorkingPath(dir, "pkg_alias/utf8.go"); err != nil || ok {
		t.Errorf("symlinked parent directory must be rejected: ok=%v err=%v", ok, err)
	}

	// Genuine regular-file read errors still propagate when non-root.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		unreadable := filepath.Join(dir, "pkg/side.go")
		if err := os.Chmod(unreadable, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o644) })
		if _, _, err := readRegularWorkingFile(dir, "pkg/side.go"); err == nil {
			t.Errorf("expected genuine permission error on unreadable regular file to propagate")
		}
	}
}

func TestComputeChangeSetExcludesUnsuppressedSymlinkChurn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	writeFile := func(rel string, data []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("pkg/a.go", []byte("package pkg\nfunc A() int { return 1 }\n"))
	writeFile("pkg/b.go", []byte("package pkg\nfunc B() int { return 2 }\n"))
	if err := os.Symlink("a.go", filepath.Join(dir, "pkg", "link.go")); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	_ = os.Remove(filepath.Join(dir, "pkg", "link.go"))
	if err := os.Symlink("b.go", filepath.Join(dir, "pkg", "link.go")); err != nil {
		t.Fatal(err)
	}

	// Isolated symlink-only churn must not touch pkg/link.go, Removed, or pkg/.
	for _, head := range []string{"", "HEAD"} {
		if head == "HEAD" {
			runGit(t, dir, "add", ".")
			runGit(t, dir, "commit", "-q", "-m", "symlink-only")
			head = runGit(t, dir, "rev-parse", "HEAD")
		}
		cs, err := ComputeChangeSet(dir, base, head, nil)
		if err != nil {
			t.Fatalf("symlink-only head=%q ComputeChangeSet: %v", head, err)
		}
		if cs.TouchesFile("pkg/link.go") || slices.Contains(cs.Removed, "pkg/link.go") || len(cs.Lines["pkg/link.go"]) != 0 || cs.TouchesDirectory("pkg") {
			t.Errorf("symlink-only head=%q leaked into changeset: lines=%v removed=%v", head, cs.Lines, cs.Removed)
		}
	}

	writeFile("pkg/a.go", []byte("package pkg\nfunc A() int { return 3 }\n"))

	for _, head := range []string{"", "HEAD"} {
		if head == "HEAD" {
			runGit(t, dir, "add", ".")
			runGit(t, dir, "commit", "-q", "-m", "next")
			head = runGit(t, dir, "rev-parse", "HEAD")
		}
		cs, err := ComputeChangeSet(dir, base, head, nil)
		if err != nil {
			t.Fatalf("head=%q ComputeChangeSet: %v", head, err)
		}
		if cs.TouchesFile("pkg/link.go") || slices.Contains(cs.Removed, "pkg/link.go") || len(cs.Lines["pkg/link.go"]) != 0 {
			t.Errorf("head=%q unsuppressed symlink leaked into changeset: lines=%v removed=%v", head, cs.Lines["pkg/link.go"], cs.Removed)
		}
		if !cs.TouchesLines("pkg/a.go", 2, 2) || cs.TouchesLines("pkg/a.go", 1, 1) {
			t.Errorf("head=%q regular edit lines=%v, want exact {2}", head, cs.Lines["pkg/a.go"])
		}
	}
}
