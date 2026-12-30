package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEmptyScanFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasNotJudgedNoTests(unread []Unread) bool {
	for _, u := range unread {
		if u.NotJudged && strings.Contains(u.Reason, "no test files found") {
			return true
		}
	}
	return false
}

func TestEmptyFullScanIsNotGreen(t *testing.T) {
	t.Parallel()
	const okTest = "def test_ok(x):\n    assert x == 1\n"

	cases := []struct {
		name      string
		setup     func(t *testing.T, dir string) []string
		excludes  []string
		wantExit  int
		wantEmpty bool
	}{
		{
			name:      "empty_root",
			setup:     func(t *testing.T, dir string) []string { return nil },
			wantExit:  2,
			wantEmpty: true,
		},
		{
			name: "root_with_one_test",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "test_a.py", okTest)
				return nil
			},
			wantExit: 0,
		},
		{
			name: "vendor_path",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "vendor/test_a.py", okTest)
				return []string{"vendor"}
			},
			wantExit:  2,
			wantEmpty: true,
		},
		{
			name: "exclude_all",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "test_a.py", okTest)
				return nil
			},
			excludes:  []string{"**"},
			wantExit:  2,
			wantEmpty: true,
		},
		{
			name: "non_matching_names",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "check_a.py", okTest)
				return nil
			},
			wantExit:  2,
			wantEmpty: true,
		},
		{
			name: "one_empty_one_with_test_stays_green",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "good/test_a.py", okTest)
				if err := os.MkdirAll(filepath.Join(dir, "empty"), 0o755); err != nil {
					t.Fatal(err)
				}
				return []string{"good", "empty"}
			},
			wantExit: 0,
		},
		{
			name: "only_excluded_named_file_no_exit_2",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "test_a.py", okTest)
				return []string{"test_a.py"}
			},
			excludes: []string{"test_a.py"},
			wantExit: 0,
		},
		{
			name: "symlink_to_folder_inside_root",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "real/test_a.py", okTest)
				if err := os.Symlink(filepath.Join(dir, "real"), filepath.Join(dir, "link")); err != nil {
					t.Fatal(err)
				}
				return []string{"link"}
			},
			wantExit: 0,
		},
		{
			name: "symlink_to_folder_outside_root",
			setup: func(t *testing.T, dir string) []string {
				ext := t.TempDir()
				writeEmptyScanFile(t, ext, "test_a.py", okTest)
				if err := os.Symlink(ext, filepath.Join(dir, "extlink")); err != nil {
					t.Fatal(err)
				}
				return []string{"extlink"}
			},
			wantExit: 2,
		},
		{
			name: "named_unknown_file_type_no_exit_2",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "README.md", "# hello\n")
				return []string{"README.md"}
			},
			wantExit: 0,
		},
		{
			name: "unreadable_file_in_folder_counts_as_found",
			setup: func(t *testing.T, dir string) []string {
				huge := strings.Repeat("def test_a(): pass\n", 250000) // > 4 MiB
				writeEmptyScanFile(t, dir, "test_huge.py", huge)
				return nil
			},
			wantExit: 2,
		},
		{
			name: "symlink_file_in_folder_counts_as_found",
			setup: func(t *testing.T, dir string) []string {
				writeEmptyScanFile(t, dir, "real.py", okTest)
				if err := os.Symlink(filepath.Join(dir, "real.py"), filepath.Join(dir, "test_link.py")); err != nil {
					t.Fatal(err)
				}
				return nil
			},
			wantExit: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			paths := tc.setup(t, dir)
			res, err := Run(Options{Root: dir, Paths: paths, Excludes: tc.excludes, Gate: true})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.ExitCode != tc.wantExit {
				t.Fatalf("exit=%d, want %d (scanned=%d unread=%+v)", res.ExitCode, tc.wantExit, res.Report.FilesScanned, res.Report.Unread)
			}
			if tc.wantEmpty && !hasNotJudgedNoTests(res.Report.Unread) {
				t.Fatalf("expected 'not judged: no test files found' notice, got %+v", res.Report.Unread)
			}
			if tc.name == "one_empty_one_with_test_stays_green" {
				found := false
				for _, u := range res.Report.Unread {
					if u.Path == "empty" && u.Reason == "no test files found" && !u.NotJudged {
						found = true
					}
				}
				if !found {
					t.Fatalf("expected non-fatal 'no test files found' notice on empty, got %+v", res.Report.Unread)
				}
			}
			if !tc.wantEmpty && hasNotJudgedNoTests(res.Report.Unread) {
				t.Fatalf("unexpected 'not judged: no test files found' notice, got %+v", res.Report.Unread)
			}
			if tc.name == "named_unknown_file_type_no_exit_2" {
				found := false
				for _, u := range res.Report.Unread {
					if u.Path == "README.md" && !u.NotJudged {
						found = true
					}
				}
				if !found {
					t.Fatalf("expected non-fatal notice on README.md, got %+v", res.Report.Unread)
				}
			}
		})
	}
}

func TestRootMustBeFolder(t *testing.T) {
	t.Parallel()
	const okTest = "def test_ok(x):\n    assert x == 1\n"

	dir := t.TempDir()
	filePath := filepath.Join(dir, "test_weak.py")
	writeEmptyScanFile(t, dir, "test_weak.py", okTest)

	subDir := filepath.Join(dir, "sub")
	writeEmptyScanFile(t, subDir, "test_ok.py", okTest)

	fileLink := filepath.Join(dir, "link_to_file")
	if err := os.Symlink(filePath, fileLink); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(dir, "link_to_dir")
	if err := os.Symlink(subDir, dirLink); err != nil {
		t.Fatal(err)
	}
	missingPath := filepath.Join(dir, "does_not_exist")

	for _, tc := range []struct {
		name    string
		root    string
		changed string
		gate    bool
		wantErr bool
	}{
		{name: "file_gate", root: filePath, gate: true, wantErr: true},
		{name: "file_no_gate", root: filePath, gate: false, wantErr: true},
		{name: "file_changed", root: filePath, changed: "HEAD", gate: false, wantErr: true},
		{name: "missing_path", root: missingPath, gate: true, wantErr: true},
		{name: "link_to_file", root: fileLink, gate: true, wantErr: true},
		{name: "folder_ok", root: subDir, gate: true, wantErr: false},
		{name: "link_to_folder_ok", root: dirLink, gate: true, wantErr: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res, err := Run(Options{Root: tc.root, Changed: tc.changed, Gate: tc.gate})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error '--root must be a folder', got nil (exit=%d)", res.ExitCode)
				}
				if !strings.Contains(err.Error(), "--root must be a folder") {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if res.ExitCode != 0 {
				t.Fatalf("exit=%d, want 0 (unread=%+v)", res.ExitCode, res.Report.Unread)
			}
		})
	}
}
