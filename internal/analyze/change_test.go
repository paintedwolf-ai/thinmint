package analyze

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkingTreeComparison(t *testing.T) {
	repo := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(cwd); err != nil {
			t.Error(err)
		}
	})
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	run("init", "-q")
	examples := map[string][2]string{
		"test_missing.py": {"def test_case():\n    assert x == 1\n    assert y == 2\n", "def test_case():\n    assert y == 2\n"},
		"test_smaller.py": {"def test_case():\n    assert 'abc' in out\n    assert x == 1\n", "def test_case():\n    assert x == 1\n    assert 'b' in out\n"},
		"test_reorder.py": {"def test_case():\n    assert x == 1\n    assert y == 2\n", "def test_case():\n    assert y == 2\n    assert x == 1\n"},

		"api_test.go": {`package p
 func TestRead(t *testing.T) {if result != "abc" { t.Fatal(result) }}`, `package p
 func TestRead(t *testing.T) {if result == nil { t.Fatal(result) }}`},
		"test_api.py": {"def test_read():\n    assert data == 42\n", "def test_read():\n    assert data is not None\n"},
		"app.test.ts": {`it("read",()=>expect(value).toBe(42))`, `it("read",()=>expect(value).toBeDefined())`},
		"app.test.js": {`test("read",()=>expect(value).toBe(42))`, `test("read",()=>expect(value).toBeTruthy())`},
		"lib.rs":      {`#[test] fn check(){assert_eq!(out, Some(42));}`, `#[test] fn check(){assert!(out.is_some());}`},
		"drop_test.go": {`package p
 func TestRead(t *testing.T) {if result != 2 {t.Fail()}}`, `package p
 func TestRead(t *testing.T) { doSomething() }`},
		"skip.test.ts": {`it("case",()=>expect(x).toBe(1))`, `it.skip("case",()=>expect(x).toBe(1))`},
		"control_test.go": {`package p
 func TestRun(t *testing.T) { if code != 1 {t.Fail()} }`, `package p
 func TestRun(t *testing.T) { if code != 2 {t.Fail()} }`},
	}
	for i := range 2 {
		for path, pair := range examples {
			if err := os.WriteFile(filepath.Clean(path), []byte(pair[i]), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if i == 0 {
			run("add", ".")
			run("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "base")
		}
	}
	r, err := Scan(nil, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	var changed []string
	for _, f := range r.Findings {
		if f.Rule >= "T500" {
			changed = append(changed, f.Rule)
		}
	}
	slices.Sort(changed)
	if !slices.Equal(changed, []string{"T501", "T501", "T501", "T501", "T501", "T501", "T502", "T503", "T504"}) {
		t.Fatalf("%+v", r)
	}
}

func TestMembershipWideningNeedsASharedOperandAndASatisfyingExample(t *testing.T) {
	old := event{name: "equal", args: []term{{kind: "id", raw: "status"}, {kind: "text", raw: `"ready"`}}}
	for _, tc := range []struct{ receiver, part, want string }{
		{"status", `"ready"`, `"ready!"`},
		{"status", `"read"`, `"ready!"`},
		{"status", `"gone"`, ""},
		{"message", `"ready"`, ""},
	} {
		next := event{name: "contains", args: []term{{kind: "id", raw: tc.receiver}, {kind: "text", raw: tc.part}}}
		if got := witness(old, next); got != tc.want {
			t.Fatalf("receiver=%s, part=%s: got %q", tc.receiver, tc.part, got)
		}
	}
}
