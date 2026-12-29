package core

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestChangedGateUntouchedLinksAndLargeFiles(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	// 1. Symlink untouched -> exit 0.
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.Symlink("target_test.py", filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "link_test.py")
	runGit(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("untouched symlink must exit 0, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 2. Symlink target changed -> exit 2.
	if err := os.Remove(filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other_test.py", filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("changed symlink target must exit 2, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 3. Symlink deleted -> exit 0.
	if err := os.Remove(filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("deleted symlink must exit 0, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 4. Regular file replaced by a symlink (even with matching target text) -> exit 2.
	dir2 := t.TempDir()
	runGit(t, dir2, "init")
	if err := os.WriteFile(filepath.Join(dir2, "a_test.py"), []byte("target_test.py"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir2, "add", "a_test.py")
	runGit(t, dir2, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "base")
	if err := os.Remove(filepath.Join(dir2, "a_test.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target_test.py", filepath.Join(dir2, "a_test.py")); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir2, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("regular file replaced by symlink must exit 2, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 5. Large file (>4 MiB) untouched -> exit 0; changed -> exit 2.
	dir3 := t.TempDir()
	runGit(t, dir3, "init")
	big := bytes.Repeat([]byte("#x\n"), (fileLimit/3)+100)
	if err := os.WriteFile(filepath.Join(dir3, "big_test.py"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir3, "add", "big_test.py")
	runGit(t, dir3, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "base")
	res, err = Run(plan, Options{Root: dir3, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("untouched large file must exit 0, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}
	big2 := append(bytes.Clone(big), '#')
	if err := os.WriteFile(filepath.Join(dir3, "big_test.py"), big2, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir3, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("changed large file must exit 2, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}
}
