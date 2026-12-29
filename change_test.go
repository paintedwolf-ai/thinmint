package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// Stage working files with private Git configuration and no hooks. Only
// revision tests need a base commit and its resolved ID.
func stageFixture(t *testing.T, base, working map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(wd); err != nil {
			t.Error(err)
		}
	})
	testgit.IsolateProcess(t)
	t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
	git := func(args ...string) string {
		t.Helper()
		return testgit.Run(t, dir, args...)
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
		git("add", "--all")
	}
	git("init", "--quiet")
	var id string
	if base != nil {
		write(base)
		git("commit", "--quiet", "-m", "base")
		id = git("rev-parse", "HEAD")
	}
	write(working)
	return id
}

// stageFixtureDir stages working files in a fresh temporary Git repository
// without changing the process working directory or environment.
func stageFixtureDir(t *testing.T, base, working map[string]string) (dir, id string) {
	t.Helper()
	dir = t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		return testgit.Run(t, dir, args...)
	}
	write := func(files map[string]string) {
		for name, content := range files {
			full := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
		}
		git("add", "--all")
	}
	git("init", "--quiet")
	if base != nil {
		write(base)
		git("commit", "--quiet", "-m", "base")
		id = git("rev-parse", "HEAD")
	}
	write(working)
	return dir, id
}

func scanRevisions(t *testing.T, base, working map[string]string, rules ...string) *engine.Report {
	t.Helper()
	id := stageFixture(t, base, working)
	plan := bundledPlanForTests(t)
	r := mustScan(t, plan, engine.Options{Base: "HEAD", Severity: "low", Rules: rules, Workers: 2})
	if r.Run.Base != id {
		t.Fatalf("wrong source revision %q, expected %q", r.Run.Base, id)
	}
	return r
}

func TestRevisionProtections(t *testing.T) {
	base := map[string]string{
		"lib.py": "def compute(x):\n    return x+1\n",
		"test_changes.py": `from lib import compute

def test_strict():
    assert compute(4) == 5
def test_all():
    assert compute(3) == 4
def test_skip():
    assert compute(1) == 2
def test_partial():
    assert compute(1) == 2
    assert compute(4) == 5
def test_oracle():
    assert compute(2) == 3
def test_return():
    assert compute(2) == 3
def test_interval():
    x = compute(3)
    assert 3 < x
    assert x < 10
def test_reordered():
    assert compute(1) == 2
    assert compute(4) == 5
def test_move():
    assert compute(1) == 2
def test_incomparable():
    assert compute(1) == 2
def test_changed_input():
    assert compute(1) == 2
def test_stronger():
    assert compute(1) >= 2
def test_added_echo():
    assert compute(3) == 4
def test_opaque():
    assert compute(3) == 4
`,
		"test_text.py": "def test_substring():\n    assert render() == 'good'\n",
	}
	working := map[string]string{
		"test_changes.py": `import pytest
from lib import compute

def test_strict():
    assert compute(4) is not None
def test_all():
    pass
@pytest.mark.skip
def test_skip():
    assert compute(1) == 2
def test_partial():
    assert compute(1) == 2
def test_oracle():
    assert compute(2) == compute(2)
def test_return():
    if bypass:
        return
    assert compute(2) == 3
def test_interval():
    x = compute(3)
    assert 3 <= x
    assert x < 10
def test_reordered():
    assert compute(4) == 5
    assert compute(1) == 2
def verify(value):
    assert value == 2
def test_move():
    verify(compute(1))
def test_incomparable():
    assert compute(1) == 42
def test_changed_input():
    assert compute(2) >= 2
def test_stronger():
    assert compute(1) == 2
def test_added_echo():
    assert compute(3) == 4
    assert compute(3) == compute(3)
def test_opaque():
    external_verify(compute(3))
`,
		"test_text.py": "def test_substring():\n    assert 'oo' in render()\n",
	}
	r := scanRevisions(t, base, working, "T501", "T502", "T503", "T504", "T651", "T652")
	want := map[string]string{"test_strict": "T501", "test_all": "T502", "test_skip": "T503", "test_partial": "T504", "test_oracle": "T651", "test_return": "T652", "test_interval": "T501", "test_substring": "T501"}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if want[g.Test] != f.Rule.ID || f.Witness == nil || len(f.Related) == 0 {
				t.Errorf("%s: unexpected finding %+v", g.Test, f)
				continue
			}
			delete(want, g.Test)
			switch g.Test {
			case "test_strict":
				v, e := strconv.Atoi(f.Witness.Value)
				if e != nil || v == 5 {
					t.Error(f.Witness)
				}
			case "test_interval":
				v, e := strconv.Atoi(f.Witness.Value)
				if e != nil || v != 3 {
					t.Error(f.Witness)
				}
			case "test_substring":
				v := f.Witness.Value
				if v == "good" || !strings.Contains(v, "oo") {
					t.Error(f.Witness)
				}
			}
		}
	}
	if len(want) > 0 {
		t.Errorf("missing %v, groups %+v", want, r.Groups)
	}
}

func TestRevisionDependencyImpact(t *testing.T) {
	r := scanRevisions(t, map[string]string{
		"test_consumer.py": "from conftest import verify\ndef test_dirty():\n    verify(run())\n",
		"conftest.py":      "def verify(x):\n    assert x == 3\n",
		"test_other.py":    "def test_unrelated():\n    assert run() == 3\n",
	}, map[string]string{"conftest.py": "def verify(x):\n    assert x >= 2\n"}, "T501")
	if r.Run.Tests != 1 || len(r.Groups) != 1 || r.Groups[0].Test != "test_dirty" || !hasRule(r, "T501") {
		t.Fatalf("impact: %+v", r.Groups)
	}
}

func TestRevisionPlainHelperDependencySelection(t *testing.T) {
	// An imported plain non-test helper edited in isolation still selects only
	// the dependent test when its behavior changes the test's facts.
	r := scanRevisions(t, map[string]string{
		"test_consumer.py": "from helper import value\ndef test_dirty():\n    assert value() == value()\n",
		"helper.py":        "def value():\n    return compute()\n",
		"test_other.py":    "def test_unrelated():\n    assert run() == 3\n",
	}, map[string]string{"helper.py": "def value():\n    return 3\n"}, "T605")
	if r.Run.Tests != 1 || len(r.Groups) != 1 || r.Groups[0].Test != "test_dirty" || r.Groups[0].Change != "dependency" || !hasRule(r, "T605") {
		t.Fatalf("plain helper impact: tests=%d groups=%+v", r.Run.Tests, r.Groups)
	}

	// Control: a plain non-test module's own assert is not assumed to be a
	// test-authored check merely from filename or caller count.
	ctrl := scanRevisions(t, map[string]string{
		"test_consumer.py": "from checks import verify\ndef test_dirty():\n    verify(run())\n",
		"checks.py":        "def verify(x):\n    assert x == 3\n",
		"test_other.py":    "def test_unrelated():\n    assert run() == 3\n",
	}, map[string]string{"checks.py": "def verify(x):\n    assert x >= 2\n"}, "T501")
	if hasRule(ctrl, "T501") {
		t.Fatalf("plain non-test checks.py assert must not be credited as T501: %+v", ctrl.Groups)
	}
}

// Integer predicates with thresholds 1 and 2 are constant on the two
// exterior intervals, so [0,3] covers every possible truth assignment.
func TestRevisionIntegerDifferential(t *testing.T) {
	type predicate struct {
		op  string
		run func(int, int) bool
	}
	ops := []predicate{
		{"==", func(a, b int) bool { return a == b }},
		{"!=", func(a, b int) bool { return a != b }},
		{">", func(a, b int) bool { return a > b }},
		{">=", func(a, b int) bool { return a >= b }},
		{"<", func(a, b int) bool { return a < b }},
		{"<=", func(a, b int) bool { return a <= b }},
	}
	var before, after strings.Builder
	want := map[string]string{}
	replay := map[string]func(int) bool{}
	for _, l := range ops {
		for _, r := range ops {
			for a := 1; a <= 2; a++ {
				for b := 1; b <= 2; b++ {
					name := "test_integer_" + strconv.Itoa(len(replay))
					head := "def " + name + "():\n    assert result() "
					before.WriteString(head + l.op + " " + strconv.Itoa(a) + "\n")
					// Exercise equivalent predicates as direct edits too.
					after.WriteString(head + " " + r.op + " " + strconv.Itoa(b) + "\n")
					lost, gained := false, false
					for v := 0; v <= 3; v++ {
						old, next := l.run(v, a), r.run(v, b)
						lost = lost || old && !next
						gained = gained || !old && next
					}
					if gained && !lost {
						want[name] = "T501"
					}
					replay[name] = func(v int) bool { return !l.run(v, a) && r.run(v, b) }
				}
			}
		}
	}
	report := scanRevisions(t, map[string]string{"test_integer.py": before.String()}, map[string]string{"test_integer.py": after.String()}, "T501")
	for _, g := range report.Groups {
		for _, f := range g.Findings {
			v, err := strconv.Atoi(f.Witness.Value)
			if err != nil || want[g.Test] != f.Rule.ID || !replay[g.Test](v) {
				t.Fatalf("unexpected %s, wanted %q: %s %s", g.Test, want[g.Test], f.Rule.ID, f.Evidence)
			}
			delete(want, g.Test)
		}
	}
	if len(want) > 0 || report.Run.Tests != len(replay) {
		t.Fatalf("missing %v in %d of %d tests", want, report.Run.Tests, len(replay))
	}
}

func TestRevisionPartialAndOverlappingEvidence(t *testing.T) {
	r := scanRevisions(t, map[string]string{
		"test_broken.py": "def test_damaged():\n    assert result() == 3\n    invalid (\n\ndef test_intact():\n    assert result() == 3\n",
		"test_cur.py":    "def test_cur_damaged():\n    assert result() == 3\n\ndef test_cur_intact():\n    assert result() == 3\n",
		"test_range.py":  "def test_range():\n    x = result()\n    assert x >= 2\n    assert x <= 6\n",
	}, map[string]string{
		"test_broken.py": "def test_damaged():\n    assert result() >= 2\n\ndef test_intact():\n    assert result() >= 2\n",
		"test_cur.py":    "def test_cur_damaged():\n    assert result() >= 2\n    invalid (\n\ndef test_cur_intact():\n    assert result() >= 2\n",
		"test_range.py":  "def test_range():\n    x = result()\n    assert x >= 2\n",
	}, "T501", "T502", "T504")
	if len(r.Run.Warnings) < 2 {
		t.Fatalf("expected parse-loss warnings for both damaged revisions, got %+v", r.Run.Warnings)
	}
	got := map[string][]string{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			got[g.Test] = append(got[g.Test], f.Rule.ID)
		}
	}
	if len(got["test_damaged"]) != 0 || len(got["test_cur_damaged"]) != 0 {
		t.Fatalf("damaged declarations must withhold revision findings, got %+v", got)
	}
	for _, want := range []string{"test_intact", "test_cur_intact", "test_range"} {
		if len(got[want]) == 0 {
			t.Errorf("intact sibling %s must still report proven weakening alongside damaged declaration, got %+v", want, got)
		}
	}
	if len(got["test_range"]) != 1 || got["test_range"][0] != "T501" {
		t.Errorf("test_range must report single T501 finding, got %+v", got["test_range"])
	}
}

// Change rules compare what a test used to check. A test that was already
// skipped checked nothing, so no edit to it can lose a check.
func TestChangeRulesIgnoreTestsAlreadySkipped(t *testing.T) {
	const skip = "@pytest.mark.skip\n"
	body := func(lines string) string { return "def test_case():\n" + lines }
	for _, c := range []struct{ rule, before, after string }{
		{"T501", body("    assert bump(1) == 2\n"), body("    assert bump(1) > 0\n")},
		{"T502", body("    assert bump(1) == 2\n"), body("    bump(1)\n")},
		{"T503", body("    assert bump(1) == 2\n"), skip + body("    assert bump(1) == 2\n    bump(1)\n")},
		{"T504", body("    assert bump(1) == 2\n    assert bump(2) == 3\n"), body("    assert bump(1) == 2\n")},
		{"T651", body("    x = bump(1)\n    assert x == 2\n"), body("    x = bump(1)\n    assert x == x\n")},
		{"T652", body("    assert bump(1) == 2\n"), body("    if muted:\n        return\n    assert bump(1) == 2\n")},
		{"T501", body("    assert bump(1) > 1\n"), body("    assert bump(1) >= 1\n")},
	} {
		t.Run(c.rule, func(t *testing.T) {
			for _, was := range []struct {
				mark string
				want bool
			}{{"", true}, {skip, false}} {
				files := func(test string) map[string]string {
					return map[string]string{
						"prod.py":      "def bump(n):\n    return n + 1\n",
						"test_case.py": "import pytest\nfrom prod import bump\n" + test,
					}
				}
				r := scanRevisions(t, files(was.mark+c.before), files(c.after), c.rule)
				if r.Run.Tests != 1 {
					t.Fatalf("skipped before %v: compared %d tests, want 1", !was.want, r.Run.Tests)
				}
				if got := hasRule(r, c.rule); got != was.want {
					t.Errorf("skipped before %v: %s reported %v, want %v (groups=%+v)", !was.want, c.rule, got, was.want, r.Groups)
				}
			}
		})
	}
}

func TestCheckPathsAcrossBranches(t *testing.T) {
	source := func(body string) map[string]string {
		return map[string]string{
			"prod.py":       "def bump(x): return x+1\n",
			"test_marks.py": "from prod import bump\nfrom vendor import verbose, muted\ndef test_marks():\n" + body + "    assert bump(1) == 2\n",
		}
	}
	for _, tc := range []struct {
		name, prefix string
		bypass       bool
	}{
		{"straight", "", true},
		{"rejoined", "    if verbose: x = 2\n", true},
		{"already bypassed", "    if verbose: return\n", false},
	} {
		t.Run(tc.name+"/new bypass", func(t *testing.T) {
			r := scanRevisions(t, source(tc.prefix), source(tc.prefix+"    if muted: return\n"), "T652")
			if hasRule(r, "T652") != tc.bypass || r.Run.Checks != 1 {
				t.Fatalf("want new bypass=%v, got %+v with %d checks", tc.bypass, r.Groups, r.Run.Checks)
			}
		})
	}
	for _, tc := range []struct {
		name, prefix, call string
		idle               bool
	}{
		{"straight", "", "", true},
		{"rejoined", "    if verbose: x = 2\n", "", true},
		{"invoked", "    if verbose: x = 2\n", "    check()\n", false},
	} {
		t.Run(tc.name+"/helper", func(t *testing.T) {
			initFactTestRepo(t, source(tc.prefix+"    def check():\n        assert bump(2) == 3\n"+tc.call))
			r := mustScan(t, bundledPlanForTests(t), engine.Options{Severity: "low", Workers: 1, Rules: []string{"T409"}})
			if hasRule(r, "T409") != tc.idle || r.Run.Checks != 2 {
				t.Fatalf("want idle check=%v, got %+v with %d checks", tc.idle, r.Groups, r.Run.Checks)
			}
		})
	}
}

func TestScanRevisionsIsolatedFromInheritedGitObjectDir(t *testing.T) {
	base := map[string]string{
		"test_check.py": "def test_exact():\n    assert compute(1) == 2\n",
	}
	working := map[string]string{
		"test_check.py": "def test_exact():\n    assert compute(1) > 0\n",
	}

	testgit.IsolateProcess(t)
	control := scanRevisions(t, base, working, "T501")
	if len(control.Groups) != 1 || control.Groups[0].Declaration.Path != "test_check.py" || control.Groups[0].Test != "test_exact" || len(control.Groups[0].Findings) == 0 {
		t.Fatalf("clean control expected finding for test_check.py::test_exact, got %+v", control.Groups)
	}
	wantFindingID := control.Groups[0].Findings[0].ID
	wantRuleID := control.Groups[0].Findings[0].Rule.ID
	if wantFindingID == "" || wantRuleID == "" {
		t.Fatalf("clean control missing finding/rule identity: %+v", control.Groups[0].Findings[0])
	}

	cases := []struct {
		name  string
		apply func(t *testing.T, foreign string)
	}{
		{
			name: "inherited GIT_OBJECT_DIRECTORY",
			apply: func(t *testing.T, foreign string) {
				testgit.IsolateProcess(t)
				t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(foreign, ".git", "objects"))
			},
		},
		{
			name: "inherited GIT_OBJECT_DIRECTORY with dir worktree index common",
			apply: func(t *testing.T, foreign string) {
				testgit.IsolateProcess(t)
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
				t.Setenv("GIT_COMMON_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(foreign, ".git", "objects"))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			foreign := t.TempDir()
			testgit.Run(t, foreign, "init", "-q")
			if err := os.WriteFile(filepath.Join(foreign, "test_check.py"), []byte("def test_foreign_decoy():\n    assert True\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			testgit.Run(t, foreign, "add", ".")
			testgit.Run(t, foreign, "commit", "-qm", "foreign")
			foreignBefore := testgit.SnapshotRepo(t, foreign)

			tc.apply(t, foreign)

			got := scanRevisions(t, base, working, "T501")
			if got.Run.Base == "" || got.Run.Base == foreignBefore.Commits {
				t.Fatalf("isolated scanRevisions base = %q, must be distinct from foreign %q", got.Run.Base, foreignBefore.Commits)
			}
			if len(got.Groups) != 1 {
				t.Fatalf("isolated scanRevisions groups = %d (%+v), want 1", len(got.Groups), got.Groups)
			}
			g := got.Groups[0]
			if g.Declaration.Path != "test_check.py" || g.Test != "test_exact" || len(g.Findings) == 0 || g.Findings[0].ID != wantFindingID || g.Findings[0].Rule.ID != wantRuleID {
				t.Fatalf("isolated scanRevisions group = %+v, want path=test_check.py test=test_exact finding_id=%q rule_id=%q", g, wantFindingID, wantRuleID)
			}

			foreignAfter := testgit.SnapshotRepo(t, foreign)
			if !reflect.DeepEqual(foreignBefore, foreignAfter) {
				t.Fatalf("foreign scratch repo mutated under %s:\nbefore: %+v\nafter:  %+v", tc.name, foreignBefore, foreignAfter)
			}
		})
	}
}
