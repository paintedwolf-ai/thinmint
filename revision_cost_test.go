package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// Revision scans with shared content and selective lowering must still select
// moved files, tests whose helpers changed, and Go tests under a changed go.mod.
func TestRevisionSelectionPreservedUnderSelectiveLowering(t *testing.T) {
	t.Run("moved without edits", func(t *testing.T) {
		base := map[string]string{
			"old.test.ts": `import { test, expect } from "vitest";
test("rows", () => {
  const rows = fetch();
  for (const row of rows) { expect(row).toBeTruthy(); }
});
`,
		}
		working := map[string]string{
			"new.test.ts": base["old.test.ts"],
		}
		r1 := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Workers: 1})
		r6 := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Workers: 6})
		if !reflect.DeepEqual(r1.Groups, r6.Groups) || !reflect.DeepEqual(r1.Run, r6.Run) {
			t.Fatal("1 vs 6 workers differed on moved file")
		}
		if len(r1.Groups) != 1 || r1.Groups[0].Change != "moved" {
			t.Fatalf("expected 1 moved group, got %+v", r1.Groups)
		}
		direct := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Direct: true, Severity: "low", Workers: 6})
		if len(direct.Groups) != 0 {
			t.Fatalf("--direct should exclude moved-only file, got %+v", direct.Groups)
		}
	})

	t.Run("helper dependency edit selects unchanged test", func(t *testing.T) {
		base := map[string]string{
			"helper.py": "def tag(x):\n    return x\n",
			"test_dep.py": `from helper import tag

def test_dep():
    assert 'a' in tag('a')
`,
		}
		working := map[string]string{
			"helper.py":   "def tag(x):\n    return x + ''\n",
			"test_dep.py": base["test_dep.py"],
		}
		r1 := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Workers: 1})
		r6 := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Workers: 6})
		if !reflect.DeepEqual(r1.Groups, r6.Groups) {
			t.Fatal("1 vs 6 workers differed on dependency edit")
		}
		if len(r1.Groups) != 1 || r1.Groups[0].Change != "dependency" {
			t.Fatalf("expected 1 dependency group, got %+v", r1.Groups)
		}
		direct := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Direct: true, Severity: "low", Workers: 6})
		if len(direct.Groups) != 0 {
			t.Fatalf("--direct should exclude dependency-only edit, got %+v", direct.Groups)
		}
	})

	t.Run("go.mod selects a Go test when an import means something else", func(t *testing.T) {
		base := map[string]string{
			"go.mod": "module example.com/m\n\ngo 1.23\n",
			"helper/h.go": `package helper
import "testing"
func Check(t *testing.T, v int) {
	t.Helper()
	if v != v { t.Fatal() }
}
`,
			"use_test.go": `package use
import (
	"testing"
	"example.com/m/helper"
)
func TestRows(t *testing.T) {
	rows := fetch()
	for _, row := range rows {
		helper.Check(t, row)
	}
}
`,
		}
		for mod, want := range map[string]int{
			"module example.com/other\n\ngo 1.23\n": 1,
			"module example.com/m\n\ngo 1.24\n":     0,
		} {
			working := map[string]string{"go.mod": mod, "helper/h.go": base["helper/h.go"], "use_test.go": base["use_test.go"]}
			r := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Workers: 4, Diagnostics: true})
			if r.Run.Tests != want || len(r.Diagnostics) != want || want == 1 && r.Diagnostics[0].Change != "dependency" {
				t.Errorf("%q: %d tests, expected %d: %+v", mod, r.Run.Tests, want, r.Diagnostics)
			}
		}
	})
}

// Two bounds in one file can exclude every constant answer. Each neighbour of
// a test decides whether it is reported, although its own facts are the same.
func TestNeighboursInAFile(t *testing.T) {
	const kept = "from prod import bump\n\ndef test_kept():\n    x = bump(1)\n    assert x > 1\n"
	const low = "\ndef test_low():\n    assert bump(-9) < 1\n"
	const high = "\ndef test_low():\n    assert bump(-9) < 9\n"
	const prod = "def bump(n):\n    return n + 1\n\ndef free(n=2):\n    return n + 1\n"
	const alone = "\nfrom prod import free\n\ndef test_alone():\n    assert free() == 3\n"
	for name, c := range map[string]struct {
		before, after, other string
		tests                int // that changed, which the run counts
		found                bool
	}{
		"removed":                 {before: kept + low, after: kept, found: true},
		"changed":                 {before: kept + low, after: kept + high, tests: 1, found: true},
		"added":                   {before: kept, after: kept + low, tests: 1},
		"comment":                 {before: kept, after: "# bounds\n" + kept},
		"removed in another file": {before: kept, after: kept, other: "from prod import bump\n" + low},
	} {
		t.Run(name, func(t *testing.T) {
			base := map[string]string{"prod.py": prod, "test_kept.py": c.before, "test_other.py": c.other + alone}
			working := map[string]string{"prod.py": prod, "test_kept.py": c.after, "test_other.py": alone}
			r := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Workers: 2})
			if hasRuleForTest(*r, "T633", "test_kept") != c.found {
				t.Errorf("T633 found is not %v: %+v", c.found, r.Groups)
			}
			if r.Run.Tests != c.tests {
				t.Errorf("%d tests are counted, want %d", r.Run.Tests, c.tests)
			}
		})
	}
}

func scanRevisionExact(t *testing.T, base, working map[string]string, opts engine.Options) *engine.Report {
	t.Helper()
	endIfWaiting(t, working)
	dir := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_DATE", "2020-01-01T00:00:00Z")
	t.Setenv("GIT_COMMITTER_DATE", "2020-01-01T00:00:00Z")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(files map[string]string) {
		for name, content := range files {
			if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	git("init", "--quiet")
	write(base)
	git("add", "--all")
	git("commit", "--quiet", "-m", "base")
	for name := range base {
		if _, ok := working[name]; !ok {
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(working)
	git("add", "--all")
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
