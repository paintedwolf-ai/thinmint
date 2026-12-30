package core

import (
	"os"
	"path/filepath"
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
	writeRepoFile(t, repo, "services/other/test_outside.py", "def test_old():\n    assert len([1]) >= 0\n")
	runGit(t, repo, "add", ".")
	runGit(t, repo, "commit", "-m", "base")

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
	// Changed file outside services/api must not leak in.
	writeRepoFile(t, repo, "outside/test_out.py", "def test_weak():\n    assert len([1]) >= 0\n")
	// Moved from services/other into services/api -> treated as new.
	if err := os.Remove(filepath.Join(repo, "services/other/test_outside.py")); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, repo, "services/api/check_moved.py", "def test_moved():\n    assert len([1]) >= 0\n")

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
	if full.Report.FilesScanned != 3 || chg.Report.FilesScanned != 3 {
		t.Fatalf("files scanned: full=%d chg=%d, want 3 (check_a, check_ack, check_moved)", full.Report.FilesScanned, chg.Report.FilesScanned)
	}
	if len(full.Report.Findings) != len(chg.Report.Findings) {
		t.Fatalf("findings len mismatch: full=%+v chg=%+v", full.Report.Findings, chg.Report.Findings)
	}
	for i := range full.Report.Findings {
		f, c := full.Report.Findings[i], chg.Report.Findings[i]
		if f.Path != c.Path || f.RuleID != c.RuleID || f.Line != c.Line {
			t.Fatalf("finding %d mismatch: full=%+v chg=%+v", i, f, c)
		}
		switch f.Path {
		case "check_moved.py", "check_a.py":
			if f.Status != "new" || c.Status != "new" {
				t.Fatalf("%s status: full=%q chg=%q, want new", f.Path, f.Status, c.Status)
			}
		case "check_ack.py":
			if f.Status != "acknowledged" || c.Status != "acknowledged" {
				t.Fatalf("check_ack.py status: full=%q chg=%q, want acknowledged", f.Status, c.Status)
			}
		}
	}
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
