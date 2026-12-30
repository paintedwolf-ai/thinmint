package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRepoFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestChangedWithSubfolderRoot(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	writeRepoFile(t, repo, "services/api/pytest.ini", "[pytest]\npython_files = check_*.py\n")
	writeRepoFile(t, repo, "services/api/acks.yaml", "- rule: T405\n  path: check_ack.py\n  text: 'assert len([1]) >= 0'\n")
	writeRepoFile(t, repo, "services/api/check_tracked.py", "def test_ok(x):\n    assert x == 1\n")
	writeRepoFile(t, repo, "services/other/test_outside.py", "def test_old():\n    assert len([1]) >= 0\n")
	writeRepoFile(t, repo, "outside/test_tracked_out.py", "def test_ok(x):\n    assert x == 1\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "base")

	// Changed tracked file inside services/api.
	writeRepoFile(t, repo, "services/api/check_tracked.py", "def test_ok(x):\n    assert len([1]) >= 0\n")
	// Changed tracked file outside services/api must not leak in.
	writeRepoFile(t, repo, "outside/test_tracked_out.py", "def test_ok(x):\n    assert len([1]) >= 0\n")
	// Changed weak test inside services/api matching its pytest.ini.
	writeRepoFile(t, repo, "services/api/check_a.py", "def test_weak():\n    assert len([1]) >= 0\n")
	// Ignored by services/api/pytest.ini.
	writeRepoFile(t, repo, "services/api/test_ignored.py", "def test_weak():\n    assert len([1]) >= 0\n")
	// Excluded relative to services/api.
	writeRepoFile(t, repo, "services/api/check_skip.py", "def test_weak():\n    assert len([1]) >= 0\n")
	// Acknowledged via acks.yaml relative to services/api (read from base commit).
	writeRepoFile(t, repo, "services/api/check_ack.py", "def test_ack():\n    assert len([1]) >= 0\n")
	// Similar prefix folder services/api2 must not leak in.
	writeRepoFile(t, repo, "services/api2/check_leak.py", "def test_weak():\n    assert len([1]) >= 0\n")
	// Deleted check outside services/api with the exact same text as a new check inside -> new.
	if err := os.Remove(filepath.Join(repo, "services/other/test_outside.py")); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repo, "services/api/check_moved.py", "def test_old():\n    assert len([1]) >= 0\n")

	subRoot := filepath.Join(repo, "services/api")
	full, err := Run(Options{Root: subRoot, Excludes: []string{"check_skip.py"}, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatalf("full Run: %v", err)
	}
	chg, err := Run(Options{Root: subRoot, Changed: "HEAD", Excludes: []string{"check_skip.py"}, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatalf("changed Run: %v", err)
	}
	if full.ExitCode != 1 || chg.ExitCode != 1 {
		t.Fatalf("exit codes: full=%d chg=%d, want 1", full.ExitCode, chg.ExitCode)
	}
	want := []struct{ path, status string }{
		{"check_a.py", "new"},
		{"check_ack.py", "acknowledged"},
		{"check_moved.py", "new"},
		{"check_tracked.py", "new"},
	}
	checkList := func(label string, rep Report) {
		t.Helper()
		if rep.FilesScanned != len(want) || len(rep.Findings) != len(want) {
			t.Fatalf("%s: scanned=%d findings=%+v, want %d", label, rep.FilesScanned, rep.Findings, len(want))
		}
		for i, w := range want {
			f := rep.Findings[i]
			if f.Path != w.path || f.Status != w.status {
				t.Fatalf("%s[%d]: got (%q, %q), want (%q, %q)", label, i, f.Path, f.Status, w.path, w.status)
			}
		}
	}
	checkList("full", full.Report)
	checkList("changed", chg.Report)

	// Symlink to the folder as --root gives the same report for full and changed.
	linkRoot := filepath.Join(t.TempDir(), "api-link")
	if err := os.Symlink(subRoot, linkRoot); err != nil {
		t.Fatal(err)
	}
	linkFull, err := Run(Options{Root: linkRoot, Excludes: []string{"check_skip.py"}, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatalf("link full Run: %v", err)
	}
	linkChg, err := Run(Options{Root: linkRoot, Changed: "HEAD", Excludes: []string{"check_skip.py"}, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatalf("link changed Run: %v", err)
	}
	checkList("link-full", linkFull.Report)
	checkList("link-changed", linkChg.Report)
}

func TestRepoPrefix(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	sub := filepath.Join(repo, "services/api")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := RepoPrefix(repo); got != "" {
		t.Fatalf("top root prefix=%q, want empty", got)
	}
	if got := RepoPrefix(sub); got != "services/api/" {
		t.Fatalf("sub root prefix=%q, want services/api/", got)
	}
	outside := t.TempDir()
	if got := RepoPrefix(outside); got != "" {
		t.Fatalf("non-git prefix=%q, want empty", got)
	}
}

func TestChangedSubfolderNoFilesKnownToGit(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	writeRepoFile(t, repo, ".gitignore", "ignored/\n")
	writeRepoFile(t, repo, "services/api/test_ok.py", "def test_ok(x):\n    assert x == 1\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "base")

	// Ignored folder: Git knows no file below it -> error.
	writeRepoFile(t, repo, "ignored/test_weak.py", "def test_weak():\n    assert len([1]) >= 0\n")
	_, err := Run(Options{Root: filepath.Join(repo, "ignored"), Changed: "HEAD", Gate: true})
	if err == nil || !strings.Contains(err.Error(), "no files known to Git below --root") {
		t.Fatalf("ignored folder: err=%v, want 'no files known to Git below --root'", err)
	}

	// Neighbor: tracked files exist below services/api, none changed -> exit 0.
	res, err := Run(Options{Root: filepath.Join(repo, "services/api"), Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatalf("unchanged subfolder: unexpected err: %v", err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("unchanged subfolder: exit=%d, want 0", res.ExitCode)
	}
}

func TestChangedSubfolderCaseDifference(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	writeRepoFile(t, repo, "services/api/pytest.ini", "[pytest]\npython_files = check_*.py\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "base")
	writeRepoFile(t, repo, "services/api/check_a.py", "def test_weak():\n    assert len([1]) >= 0\n")

	upper := filepath.Join(repo, "services/API")
	if _, err := os.Stat(upper); err != nil {
		t.Skip("case-sensitive filesystem")
	}
	lowerRes, err := Run(Options{Root: filepath.Join(repo, "services/api"), Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	upperRes, err := Run(Options{Root: upper, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatalf("upper: %v", err)
	}
	if upperRes.ExitCode != lowerRes.ExitCode || upperRes.Report.FilesScanned != lowerRes.Report.FilesScanned {
		t.Fatalf("case mismatch: lower=(exit=%d scanned=%d) upper=(exit=%d scanned=%d)",
			lowerRes.ExitCode, lowerRes.Report.FilesScanned, upperRes.ExitCode, upperRes.Report.FilesScanned)
	}
}

func TestLinkedRootNamedPaths(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	realDir := filepath.Join(base, "real")
	linkDir := filepath.Join(base, "link")
	outsideDir := filepath.Join(base, "outside")
	writeRepoFile(t, realDir, "test_a.py", "def test_weak():\n    assert len([1]) >= 0\n")
	writeRepoFile(t, outsideDir, "test_out.py", "def test_weak():\n    assert len([1]) >= 0\n")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outsideDir, "test_out.py"), filepath.Join(realDir, "test_sym.py")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		path string
	}{
		{"abs_link", filepath.Join(linkDir, "test_a.py")},
		{"abs_real", filepath.Join(realDir, "test_a.py")},
		{"relative", "test_a.py"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := Run(Options{Root: linkDir, Paths: []string{tc.path}, Gate: true})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.ExitCode != 1 || res.Report.FilesScanned != 1 || len(res.Report.Findings) != 1 || res.Report.Findings[0].Path != "test_a.py" {
				t.Fatalf("got exit=%d scanned=%d findings=%+v unread=%+v, want exit=1 test_a.py",
					res.ExitCode, res.Report.FilesScanned, res.Report.Findings, res.Report.Unread)
			}
		})
	}

	t.Run("truly_outside_stays_outside_root", func(t *testing.T) {
		t.Parallel()
		res, err := Run(Options{Root: linkDir, Paths: []string{filepath.Join(outsideDir, "test_out.py")}, Gate: true})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.ExitCode != 2 || len(res.Report.Unread) == 0 || !strings.Contains(res.Report.Unread[0].Reason, "outside root") {
			t.Fatalf("got exit=%d unread=%+v, want exit=2 outside root", res.ExitCode, res.Report.Unread)
		}
	})

	t.Run("symlinked_file_stays_nonregular", func(t *testing.T) {
		t.Parallel()
		res, err := Run(Options{Root: linkDir, Paths: []string{filepath.Join(linkDir, "test_sym.py")}, Gate: true})
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.ExitCode != 2 || len(res.Report.Unread) == 0 || !strings.Contains(res.Report.Unread[0].Reason, "nonregular") {
			t.Fatalf("got exit=%d unread=%+v, want exit=2 nonregular", res.ExitCode, res.Report.Unread)
		}
	})

	t.Run("abs_named_folder_through_link_matches_real", func(t *testing.T) {
		t.Parallel()
		writeRepoFile(t, realDir, "tests/test_keep.py", "def test_weak():\n    assert len([1]) >= 0\n")
		writeRepoFile(t, realDir, "tests/skip/test_skip.py", "def test_weak():\n    assert len([1]) >= 0\n")
		wantRes, err := Run(Options{Root: realDir, Paths: []string{"tests"}, Excludes: []string{"tests/skip/**"}, Gate: true})
		if err != nil {
			t.Fatalf("real Run: %v", err)
		}
		gotRes, err := Run(Options{Root: linkDir, Paths: []string{filepath.Join(linkDir, "tests")}, Excludes: []string{"tests/skip/**"}, Gate: true})
		if err != nil {
			t.Fatalf("link Run: %v", err)
		}
		if gotRes.ExitCode != wantRes.ExitCode || gotRes.Report.FilesScanned != wantRes.Report.FilesScanned || len(gotRes.Report.Findings) != len(wantRes.Report.Findings) {
			t.Fatalf("mismatch: got=(exit=%d scanned=%d findings=%+v) want=(exit=%d scanned=%d findings=%+v)",
				gotRes.ExitCode, gotRes.Report.FilesScanned, gotRes.Report.Findings,
				wantRes.ExitCode, wantRes.Report.FilesScanned, wantRes.Report.Findings)
		}
		if len(gotRes.Report.Findings) != 1 || gotRes.Report.Findings[0].Path != "tests/test_keep.py" {
			t.Fatalf("got findings=%+v, want only tests/test_keep.py", gotRes.Report.Findings)
		}
	})
}
