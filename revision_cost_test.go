package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// Revision scans with shared content and selective lowering must still select
// moved files, tests whose helpers changed, and Go tests under a changed go.mod.
func TestRevisionSelectionPreservedUnderSelectiveLowering(t *testing.T) {
	t.Run("moved without edits", func(t *testing.T) {
		base := map[string]string{
			"test_old.py": `def test_rows():
    assert True
`,
		}
		working := map[string]string{
			"test_new.py": base["test_old.py"],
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

	t.Run("changed go.mod selects Go test with imported helper", func(t *testing.T) {
		base := map[string]string{
			"go.mod": "module example.com/other\n\ngo 1.23\n",
			"helper/h.go": `package helper
func Bump(n int) int {
	return n + 1
}
`,
			"use_test.go": `package use
import (
	"testing"
	"example.com/m/helper"
)
func TestRows(t *testing.T) {
	x := helper.Bump(1)
	x = 2
	if x != 2 {
		t.Fatal()
	}
}
`,
		}
		working := map[string]string{
			"go.mod":      "module example.com/m\n\ngo 1.23\n",
			"helper/h.go": base["helper/h.go"],
			"use_test.go": base["use_test.go"],
		}
		r := scanRevisionExact(t, base, working, engine.Options{Base: "HEAD", Severity: "low", Workers: 4})
		if len(r.Groups) != 1 || r.Groups[0].Change != "dependency" {
			t.Fatalf("expected 1 dependency group after go.mod change, got %+v", r.Groups)
		}
	})
}

func scanRevisionExact(t *testing.T, base, working map[string]string, opts engine.Options) *engine.Report {
	t.Helper()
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
	p := bundledPlanForTests(t)
	return mustScan(t, p, opts)
}

func TestSelectedRegistrationThroughUnselectedHelper(t *testing.T) {
	const selected = "rows_test.go"
	const relay = `package rows
import "testing"
func relay(t *testing.T) { register(t) }
func TestUnrelated(t *testing.T) { t.Fatal() }
`
	source := func(want string) string {
		return `package rows
import "testing"
func TestRows(t *testing.T) { relay(t) }
func register(t *testing.T) {
 t.Run("count", func(t *testing.T) { if count() != ` + want + ` { t.Fatal() } })
}
func count() int { return 3 }
`
	}
	files := func(want string) map[string]string {
		return map[string]string{"go.mod": "module example.com/rows\n", selected: source(want), "relay_test.go": relay}
	}
	opts := engine.Options{Paths: []string{selected}, Severity: "low", Workers: 2}
	base := files("3")
	changed := files("2")
	all := scanRevisionExact(t, base, changed, opts)
	if all.Run.Tests != 2 || all.Run.Checks != 1 || all.Run.Support != 1 || len(all.Run.Errors) != 0 {
		t.Fatalf("selected test and its one subtest: %+v", all.Run)
	}
	opts.Base = "HEAD"
	// The parent depends on the child's facts. Only the child was edited.
	diff := scanRevisionExact(t, base, changed, opts)
	if diff.Run.Tests != 2 || diff.Run.Checks != 1 || len(diff.Run.Errors) != 0 {
		t.Fatalf("changed subtest and dependent parent: %+v", diff.Run)
	}
	full := opts
	full.Paths = nil
	whole := scanRevisionExact(t, base, changed, full)
	if whole.Run.Tests != diff.Run.Tests || whole.Run.Checks != diff.Run.Checks || !reflect.DeepEqual(whole.Groups, diff.Groups) || len(whole.Run.Errors) != 0 {
		t.Fatalf("different results after selecting the relay: %+v", whole.Run)
	}
	direct := opts
	direct.Direct = true
	edit := scanRevisionExact(t, base, changed, direct)
	if edit.Run.Tests != 1 || edit.Run.Checks != 1 || len(edit.Run.Errors) != 0 {
		t.Fatalf("directly changed subtest: %+v", edit.Run)
	}
	same := scanRevisionExact(t, base, base, opts)
	if same.Run.Tests != 0 || len(same.Run.Errors) != 0 {
		t.Fatalf("unchanged registration: %+v", same.Run)
	}
}

func TestChangedRunnerSettingsSelectOnlyAffectedTests(t *testing.T) {
	const source = `import pytest

async def test_fetch():
    assert True

@pytest.mark.slow
def test_store():
    assert True
`
	files := func(settings string) map[string]string {
		return map[string]string{"pytest.ini": "[pytest]\n" + settings + "\n", "test_app.py": source}
	}
	const strict, auto = "asyncio_mode = strict", "asyncio_mode = auto"
	opts := engine.Options{Base: "HEAD", Paths: []string{"test_app.py"}, Rules: []string{"T405"}, Severity: "low", Workers: 2, Diagnostics: true}
	for _, tc := range []struct {
		name, before, after string
		tests, unresolved   int
		affected            string
	}{
		{"async runner enabled", strict, auto, 1, 0, "test_fetch"},
		{"async runner no longer established", auto, strict, 1, 1, "test_fetch"},
		{"marker declared", "markers = net", "markers = slow", 1, 0, "test_store"},
		{"different marker declared", "markers = net", "markers = slower", 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := scanRevisionExact(t, files(tc.before), files(tc.after), opts)
			if len(r.Run.Errors) != 0 || len(r.Run.UnanalyzedPaths) != 0 || r.Run.Tests != tc.tests || r.Run.Unresolved != tc.unresolved {
				t.Fatalf("expected %d affected tests, %d unresolved, got %+v", tc.tests, tc.unresolved, r.Run)
			}
			if len(r.Diagnostics) != tc.tests {
				t.Fatalf("expected diagnostics for %d affected tests, got %+v", tc.tests, r.Diagnostics)
			}
			for _, d := range r.Diagnostics {
				if d.Test != tc.affected || d.Change != "dependency" || d.Unresolved != (tc.unresolved == 1) {
					t.Fatalf("expected dependency %s with %d unresolved, got %+v", tc.affected, tc.unresolved, d)
				}
			}
			if tc.affected == "" || tc.unresolved != 0 {
				if len(r.Groups) != 0 {
					t.Fatalf("unexpected constant finding: %+v", r.Groups)
				}
				return
			}
			if len(r.Groups) != 1 || r.Groups[0].Test != tc.affected || r.Groups[0].Change != "dependency" || !hasRule(r, "T405") {
				t.Fatalf("expected T405 on unchanged %s via its runner settings, got %+v", tc.affected, r.Groups)
			}
		})
	}
}

func TestChangedFileConvention(t *testing.T) {
	const file = "lib/check_logic.py"
	files := func(pattern string) map[string]string {
		return map[string]string{"pytest.ini": "[pytest]\npython_files = " + pattern + "\n", file: "def test_works():\n    assert True\n", "lib/test_elsewhere.py": "def test_other():\n    assert True\n"}
	}
	for _, tc := range []struct {
		name, before, after string
		direct              bool
		tests, unread       int
		excluded            bool
	}{
		{"enrolled", "test_*.py", "check_*.py", false, 1, 0, false},
		{"direct", "test_*.py", "check_*.py", true, 0, 0, false},
		{"both match", "check_*.py", "lib/*.py", false, 0, 0, false},
		{"excluded", "check_*.py", "test_*.py", false, 0, 0, true},
		{"direct exclusion", "check_*.py", "test_*.py", true, 0, 0, true},
		{"undecided", "check_*.py", "[ab].py", false, 0, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := scanRevisionExact(t, files(tc.before), files(tc.after), engine.Options{Base: "HEAD", Direct: tc.direct, Paths: []string{file}, Rules: []string{"T405"}, Severity: "low", Workers: 2, Diagnostics: true})
			if len(r.Run.Errors) != 0 || r.Run.Tests != tc.tests || len(r.Run.UnanalyzedPaths) != tc.unread || len(r.Diagnostics) != tc.tests || len(r.Groups) != tc.tests || len(r.Resolved) != 0 {
				t.Fatalf("unexpected selection: %+v groups %+v", r.Run, r.Groups)
			}
			if tc.excluded && len(r.Run.Warnings) == 0 {
				t.Fatal("silent loss of discovery")
			}
			if tc.tests > 0 && (r.Groups[0].Test != "test_works" || r.Groups[0].Change != "dependency" || !hasRule(r, "T405")) {
				t.Fatalf("expected newly collected constant check: %+v", r.Groups)
			}
		})
	}
}

func TestChangedFileConventionWithIndependentRunner(t *testing.T) {
	files := func(pattern string) map[string]string {
		return map[string]string{"pytest.ini": "[pytest]\npython_files = " + pattern + "\n", "check_both.py": `import unittest

class Known(unittest.TestCase):
    def test_independent(self):
        self.assertEqual(1, 1)

def test_new():
    assert True
`}
	}
	opts := engine.Options{Base: "HEAD", Rules: []string{"T405"}, Severity: "low", Diagnostics: true, Workers: 1}
	before, after := files("test_*.py"), files("check_*.py")
	included := scanRevisionExact(t, before, after, opts)
	if len(included.Diagnostics) != 1 || included.Diagnostics[0].Test != "test_new" || included.Diagnostics[0].Change != "dependency" || !hasRule(included, "T405") {
		t.Fatalf("expected only the newly matched declaration: %+v", included)
	}
	excluded := scanRevisionExact(t, after, before, opts)
	if excluded.Run.Tests != 0 || len(excluded.Run.Warnings) != 1 || len(excluded.Run.UnanalyzedPaths) != 0 || len(excluded.Resolved) != 0 {
		t.Fatalf("expected a known exclusion and no source edits: %+v", excluded)
	}
}

func TestExcludingAnUncertainFile(t *testing.T) {
	files := func(pattern string) map[string]string {
		return map[string]string{"pytest.ini": "[pytest]\npython_files = " + pattern + "\n", "test_math.py": "def test_sum():\n    assert True\n"}
	}
	r := scanRevisionExact(t, files("'test_*.py'"), files("other*.py"), engine.Options{Base: "HEAD", Rules: []string{"T405"}, Severity: "low", Workers: 1})
	if r.Run.Tests != 0 || len(r.Run.Warnings) != 1 || len(r.Resolved) != 0 || len(r.Run.UnanalyzedPaths) != 0 {
		t.Fatalf("expected warning without a claim of resolution: %+v", r)
	}
}

func TestFileExclusionsAcrossEdits(t *testing.T) {
	const source = "def test_sum():\n    assert True\n"
	const other = "class TestData:\n    def __init__(self, n): self.n = n\n"
	const open = "from vendor import Parent\nclass Other(Parent):\n    def test_extra(self): pass\n"
	const broken = source + "\nbroken = (\n"
	for _, tc := range []struct {
		name, before, after string
		unread, parseIssues int
	}{
		{"removed uncertainty", open + source, source, 0, 0},
		{"concurrent edit", source, source + "# explanation\n", 0, 0},
		{"unrelated class", other + source, other + source, 0, 0},
		{"prior uncertainty", open + source, open + source, 0, 0},
		{"prior parse loss", broken, broken, 0, 8},
		{"new uncertainty", source, open + source, 4, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := map[string]string{"pytest.ini": "[pytest]\npython_files = 'test_*.py'\n"}
			now := map[string]string{"pytest.ini": "[pytest]\npython_files = test_keep.py\n"}
			// Keep the request readable even when every excluded file has an open site.
			old["test_keep.py"], now["test_keep.py"] = source, source
			for _, path := range []string{"test_a.py", "test_b.py", "test_c.py", "test_d.py"} {
				old[path], now[path] = tc.before, tc.after
			}
			r := scanRevisionExact(t, old, now, engine.Options{Base: "HEAD", Direct: true, Severity: "low", Workers: 1})
			for _, u := range r.Run.UnanalyzedPaths {
				if u.Path == "test_keep.py" || now[u.Path] != tc.after || u.Reason == "" {
					t.Errorf("unexpected loss of coverage: %+v", u)
				}
			}
			if r.Run.Tests != 0 || len(r.Run.Warnings) != 1+tc.parseIssues || len(r.Resolved) != 0 || len(r.Run.UnanalyzedPaths) != tc.unread {
				t.Fatalf("expected one coverage warning, %d unanalyzed paths and %d parse warnings: %+v", tc.unread, tc.parseIssues, r.Run)
			}
		})
	}
}

func TestGateRunnerFileTransition(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const source = "def test_ready():\n    assert True\n"
	const config = "[pytest]\npython_files = "
	t.Run("direct coverage", func(t *testing.T) {
		repo, rules := gateRepository(t, map[string]string{"pytest.ini": config + "test*.py\n", "test_old.py": source, "check_new.py": "def test_added():\n    assert True\n"})
		writeGateFiles(t, repo, map[string]string{"pytest.ini": config + "check*.py\n"})
		exit, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--direct", "--gate", "--rules-file", rules, "--format", "json")
		r := decodeGateReport(t, out)
		if exit != 0 || r.Run.Tests != 0 || len(r.Groups) != 0 || len(r.Resolved) != 0 || len(r.Run.Warnings) != 1 {
			t.Fatalf("expected coverage warning only, gate %d (%s): %+v", exit, stderr, r)
		}
	})
	for _, tc := range []struct {
		name     string
		readable bool
		exit     int
	}{
		{"prior open declaration", true, 0},
		{"no readable test files", false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const open = "from vendor import Parent\nclass Other(Parent):\n    def test_extra(self): pass\n"
			files := map[string]string{"pytest.ini": config + "test*.py\n", "test_old.py": open + source}
			if tc.readable {
				files["test_keep.py"] = "def test_keep():\n    assert True\n"
			}
			repo, rules := gateRepository(t, files)
			writeGateFiles(t, repo, map[string]string{"pytest.ini": config + "test_keep.py\n"})
			exit, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json")
			r := decodeGateReport(t, out)
			unread := r.Run.UnanalyzedPaths
			if exit != tc.exit || len(r.Run.Warnings) != 1 || len(r.Resolved) != 0 {
				t.Fatalf("gate %d (%s): %+v", exit, stderr, r)
			}
			if tc.readable && len(unread) != 0 || !tc.readable && (len(unread) != 1 || unread[0].Path != ".") {
				t.Fatalf("unexpected unread paths: %+v", unread)
			}
		})
	}
	for _, tc := range []struct {
		name, file, before string
		exit               int
	}{
		{"enrolled", "verify.py", "test*.py", 1},
		{"hook file enrolled", "conftest.py", "test*.py", 1},
		{"previously uncertain", "verify.py", "[ab].py", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, rules := gateRepository(t, map[string]string{"pytest.ini": config + tc.before + "\n", tc.file: source})
			writeGateFiles(t, repo, map[string]string{"pytest.ini": config + tc.file + "\n"})
			exit, out, stderr := runBinary(t, bin, repo, "scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", "json")
			r := decodeGateReport(t, out)
			if exit != tc.exit || len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || r.Groups[0].Test != "test_ready" || len(r.Resolved) != 0 {
				t.Fatalf("gate %d (%s): %+v", exit, stderr, r)
			}
			g := r.Groups[0]
			if tc.exit == 0 {
				if !g.AmbiguousBase || len(r.Run.Warnings) == 0 || !g.Findings[0].BaseUnknown {
					t.Fatalf("expected uncertain base and warning: %+v", r)
				}
			} else if g.AmbiguousBase || g.Change != "dependency" || g.Findings[0].BaseUnknown {
				t.Fatalf("expected a new dependency blocker: %+v", g)
			}
		})
	}
}

func TestRunnerExclusionNotice(t *testing.T) {
	t.Parallel()
	bin := buildThinmintBinary(t)
	const config = "[pytest]\npython_files = "
	const hidden = "test<probe72>@\u202e.py"
	const literal = `test<probe72>@\u202e.py`
	repo, rules := gateRepository(t, map[string]string{
		"pytest.ini":   config + "test*.py\n",
		literal:        "def test_literal():\n    assert True\n",
		hidden:         "def test_other():\n    assert True\n",
		"test_keep.py": "def test_keep():\n    pass\n",
	})
	for _, tc := range []struct {
		pattern string
		direct  bool
		notices int
	}{
		{"test*.py", false, 0},
		{"test_keep.py", false, 1},
		{"test_keep.py", true, 1},
	} {
		writeGateFiles(t, repo, map[string]string{
			"pytest.ini":   config + tc.pattern + "\n",
			"test_keep.py": "def test_keep():\n    value = 2\n",
		})
		scan := func(format string) (string, string) {
			t.Helper()
			args := []string{"scan", "--changed", "HEAD", "--gate", "--rules-file", rules, "--format", format}
			if tc.direct {
				args = append(args, "--direct")
			}
			exit, out, stderr := runBinary(t, bin, repo, args...)
			if exit != 0 {
				t.Fatalf("%+v %s exit %d: %s %s", tc, format, exit, out, stderr)
			}
			return out, stderr
		}
		out, _ := scan("json")
		r := decodeGateReport(t, out)
		if r.Run.Tests != 1 || len(r.Run.Warnings) != tc.notices || (tc.notices == 1 && (!strings.Contains(r.Run.Warnings[0], display.Path(hidden)) || !strings.Contains(r.Run.Warnings[0], display.Path(literal)))) {
			t.Fatalf("%+v: unexpected selection %+v", tc, r.Run)
		}
		for _, format := range []string{"text", "markdown"} {
			out, stderr := scan(format)
			path, twin := `test<probe72>@\u202e.py`, `test<probe72>@\\u202e.py`
			if format == "markdown" {
				path, twin = `test&lt;probe72&gt;&#64;\\u202e.py`, `test&lt;probe72&gt;&#64;\\\\u202e.py`
			}
			if strings.Count(out, path) != tc.notices || strings.Count(out, twin) != tc.notices || strings.Count(out+stderr, "probe72") != 2*tc.notices || strings.Contains(out+stderr, "\u202e") {
				t.Errorf("%+v %s: unexpected notice in stdout=%q stderr=%q", tc, format, out, stderr)
			}
		}
	}
}

func TestRevisionOutsideSelection(t *testing.T) {
	const test = "cases/test_case.py"
	files := func(hook, note string) map[string]string {
		return map[string]string{
			test:          "def test_case():\n    assert True\n",
			"conftest.py": "import pytest\n@pytest.fixture(autouse=True)\ndef prepare():\n    " + hook + "\n",
			"README.md":   note,
		}
	}
	base := files("pass", "before")
	opts := engine.Options{Base: "HEAD", Paths: []string{test}, Severity: "low", Diagnostics: true}
	unchanged := scanRevisionExact(t, base, base, opts)
	docs := scanRevisionExact(t, base, files("pass", "after"), opts)
	if docs.Run.Tests != 0 || docs.Run.Source == "" || docs.Run.Base == "" || !reflect.DeepEqual(docs.Run, unchanged.Run) {
		t.Fatalf("documentation changed the comparison: %+v vs %+v", docs.Run, unchanged.Run)
	}
	hook := scanRevisionExact(t, base, files("assert True", "after"), opts)
	if hook.Run.Source == docs.Run.Source || len(hook.Diagnostics) != 1 || hook.Diagnostics[0].Change != "dependency" || hook.Diagnostics[0].Checks != 2 {
		t.Fatalf("missing setup check on unchanged test: %+v", hook.Diagnostics)
	}
}
