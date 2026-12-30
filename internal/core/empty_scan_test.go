package core

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRootMustBeFolder(t *testing.T) {
	t.Parallel()
	const okTest = "def test_ok(x):\n    assert x == 1\n"

	dir := t.TempDir()
	filePath := filepath.Join(dir, "test_weak.py")
	writeRepoFile(t, dir, "test_weak.py", okTest)

	subDir := filepath.Join(dir, "sub")
	writeRepoFile(t, subDir, "test_ok.py", okTest)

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
			if res.ExitCode != 0 || res.Report.FilesScanned != 1 || len(res.Report.Unread) != 0 {
				t.Fatalf("want one clean test under root, got %+v", res)
			}
		})
	}
}

func TestEmptyFullScanIsNotGreen(t *testing.T) {
	t.Parallel()
	const okTest = "def test_ok(x):\n    assert x == 1\n"
	root := t.TempDir()
	empty := Unread{Path: ".", Reason: "not judged: no test files found", NotJudged: true}
	res, err := Run(Options{Root: root, Gate: true})
	if err != nil || res.ExitCode != 2 || !slices.Equal(res.Report.Unread, []Unread{empty}) {
		t.Fatalf("empty root: got %+v err=%v", res, err)
	}
	writeRepoFile(t, root, "good/test_a.py", okTest)
	writeRepoFile(t, root, "vendor/test_a.py", okTest)
	writeRepoFile(t, root, "empty/check_a.py", okTest)
	writeRepoFile(t, root, "README.md", "# hello\n")
	writeRepoFile(t, root, "big/test_large.py", strings.Repeat(" ", fileLimit+1))
	writeRepoFile(t, root, "linked/real.py", okTest)
	if err := os.Symlink("real.py", filepath.Join(root, "linked/test_a.py")); err != nil {
		t.Fatal(err)
	}

	advisory := Unread{Path: "empty", Reason: "no test files found"}
	for _, tc := range []struct {
		name     string
		paths    []string
		excludes []string
		scanned  int
		exit     int
		notices  []Unread
	}{
		{"collected", []string{"good"}, nil, 1, 0, nil},
		{"vendor", []string{"vendor"}, nil, 0, 2, []Unread{empty}},
		{"excluded", []string{"good"}, []string{"**"}, 0, 2, []Unread{empty}},
		{"nonmatching", []string{"empty"}, nil, 0, 2, []Unread{empty}},
		{"all_empty", []string{"empty", "vendor"}, nil, 0, 2, []Unread{empty}},
		{"mixed", []string{"good", "empty"}, nil, 1, 0, []Unread{advisory}},
		{"overlap", []string{"good/test_a.py", "good"}, nil, 1, 0, nil},
		{"named", []string{"empty/check_a.py"}, nil, 1, 0, nil},
		{"named_excluded", []string{"empty/check_a.py"}, []string{"**"}, 0, 0, nil},
		{"unknown", []string{"README.md"}, nil, 0, 0, []Unread{{Path: "README.md", Reason: "unsupported file type"}}},
		{"oversized", []string{"big"}, nil, 1, 2, []Unread{{Path: "big/test_large.py", Reason: "read error: larger than 4 MiB", NotJudged: true}}},
		{"link", []string{"linked"}, nil, 1, 2, []Unread{{Path: "linked/test_a.py", Reason: "read error: nonregular", NotJudged: true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, gate := range []bool{true, false} {
				res, err := Run(Options{Root: root, Paths: tc.paths, Excludes: tc.excludes, Gate: gate})
				exit := 0
				if gate {
					exit = tc.exit
				}
				if err != nil || res.ExitCode != exit || res.Report.FilesScanned != tc.scanned || !slices.Equal(res.Report.Unread, tc.notices) {
					t.Fatalf("gate=%v got %+v err=%v, want exit=%d scanned=%d notices=%+v", gate, res, err, exit, tc.scanned, tc.notices)
				}
			}
		})
	}
}

func TestEmptyScanSettings(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config, body, source, cause string
	}{
		{"broken", "pytest.ini", "[pytest]\nbroken\n", "helper.py", "pytest.ini"},
		{"valid", "pytest.ini", "[pytest]\n", "helper.py", "."},
		{"unsupported_runner", "package.json", "{}", "index.js", "."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, tc.config, tc.body)
			writeRepoFile(t, root, tc.source, "")
			res, err := Run(Options{Root: root, Gate: true})
			if err != nil || res.ExitCode != 2 || res.Report.FilesScanned != 0 {
				t.Fatalf("expected empty gated scan, got %+v err=%v", res, err)
			}
			notices := res.Report.Unread
			if tc.config == "package.json" {
				if len(notices) != 2 || notices[0].Path != tc.config || notices[0].NotJudged {
					t.Fatalf("expected runner advisory and empty notice, got %+v", notices)
				}
				notices = notices[1:]
			}
			if len(notices) != 1 || !notices[0].NotJudged || notices[0].Path != tc.cause {
				t.Fatalf("want only %s blocking the scan, got %+v", tc.cause, notices)
			}
		})
	}
}

func TestFullScanNamedTargets(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "inside")
	link := filepath.Join(base, "alias")
	for _, dir := range []string{"inside", "outside"} {
		writeRepoFile(t, base, dir+"/pkg/test_a.py", "def test_ok(x):\n    assert x == 1\n")
		writeRepoFile(t, base, dir+"/empty/info.txt", "")
	}
	for name, target := range map[string]string{"alias": "inside", "inside/good": "pkg", "inside/bad": "../outside/pkg", "inside/jump": "empty/sub"} {
		if err := os.Symlink(target, filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
	writeRepoFile(t, root, "empty/sub/info.txt", "")
	writeRepoFile(t, root, "test_a.py", "def test_weak(x):\n    assert len(x) >= 0\n")
	for _, tc := range []struct {
		name, path string
		exit       int
	}{
		{"file", filepath.Join(link, "pkg/test_a.py"), 0},
		{"folder", filepath.Join(link, "pkg"), 0},
		{"folder_link", "good", 0},
		{"outside_file", "../outside/pkg/test_a.py", 2},
		{"outside_relative", "../outside/pkg", 2},
		{"outside_absolute", filepath.Join(base, "outside/pkg"), 2},
		{"outside_empty", "../outside/empty", 2},
		{"outside_link", "bad", 2},
		{"clean_relative", "jump/../test_a.py", 1},
		{"clean_absolute", link + "/jump/../test_a.py", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Run(Options{Root: link, Paths: []string{tc.path}, Gate: true})
			if err != nil || res.ExitCode != tc.exit {
				t.Fatalf("want exit %d, got %+v err=%v", tc.exit, res, err)
			}
			r := res.Report
			if tc.exit == 2 {
				want := Unread{Path: filepath.ToSlash(tc.path), Reason: "read error: outside root", NotJudged: true}
				if r.FilesScanned != 0 || !slices.Equal(r.Unread, []Unread{want}) {
					t.Fatalf("want refusal on target before collection, got %+v", r)
				}
				return
			}
			if r.FilesScanned != 1 || r.ChecksRecognized != 1 || len(r.Unread) != 0 {
				t.Fatalf("want one check without notices, got %+v", r)
			}
			if tc.exit == 1 && (len(r.Findings) != 1 || r.Findings[0].Path != "test_a.py") {
				t.Fatalf("want finding in cleaned root file, got %+v", r.Findings)
			}
		})
	}
}

func TestNamedLinkTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, link, dest, file string
		exit, scanned          int
		path, notice           string
	}{
		{"missing", "tests", "suite", "", 2, 0, "tests", "read error:"},
		{"loop", "tests", "tests", "", 2, 0, "tests", "read error:"},
		{"empty_folder", "tests", "suite", "suite/info.txt", 2, 0, ".", "not judged: no test files found"},
		{"missing_python", "test_a.py", "suite", "", 2, 0, "test_a.py", "read error:"},
		{"folder", "tests", "suite", "suite/test_a.py", 0, 1, "", ""},
		{"unsupported_file", "tests", "suite", "suite", 0, 0, "tests", "unsupported file type"},
		{"python_file", "test_a.py", "suite", "suite", 2, 1, "test_a.py", "read error: nonregular"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.file != "" {
				writeRepoFile(t, root, tc.file, "def test_ok(x):\n    assert x == 1\n")
			}
			if err := os.Symlink(tc.dest, filepath.Join(root, tc.link)); err != nil {
				t.Fatal(err)
			}
			res, err := Run(Options{Root: root, Paths: []string{tc.link}, Gate: true})
			if err != nil || res.ExitCode != tc.exit || res.Report.FilesScanned != tc.scanned {
				t.Fatalf("want exit=%d scanned=%d, got %+v err=%v", tc.exit, tc.scanned, res, err)
			}
			u := res.Report.Unread
			if tc.notice == "" {
				if len(u) != 0 || res.Report.ChecksRecognized != 1 {
					t.Fatalf("want one clean check, got %+v", res.Report)
				}
				return
			}
			if len(u) != 1 || u[0].Path != tc.path || u[0].NotJudged != (tc.exit == 2) {
				t.Fatalf("want one notice on %s, got %+v", tc.path, u)
			}
			if tc.notice == "read error:" && strings.HasPrefix(u[0].Reason, tc.notice) {
				return
			}
			if u[0].Reason != tc.notice {
				t.Fatalf("want %q, got %+v", tc.notice, u)
			}
		})
	}
}
