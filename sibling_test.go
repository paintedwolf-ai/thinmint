package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// A test that did not change is asked about only where a rule compares it with
// one that did.
func TestUnchangedTestsOfAChangedFile(t *testing.T) {
	const lib = "def bump(n):\n    return n + 1\ndef other(n):\n    return n * 2\n"
	const head = "from lib import bump, other\n"
	helper := func(result string) string { return "def helper(n):\n    return " + result + "\n" }
	type report struct {
		tests   int  // counted in the run
		family  bool // the finding about bump is there
		newOne  bool // and new
		changes map[string]string
	}
	for name, tc := range map[string]struct {
		before, after string
		want          report
	}{
		"own finding of the unchanged test": {
			head + "def test_same():\n    assert True\ndef test_edit():\n    assert bump(1) == 2\n",
			head + "def test_same():\n    assert True\ndef test_edit():\n    assert bump(2) == 3\n",
			report{tests: 1, changes: map[string]string{"test_edit": "modified"}},
		},
		"the first of a pair changed": {
			head + "def test_a():\n    assert bump(1) == 2\ndef test_b():\n    assert bump(2) > 1\n",
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) > 1\n",
			report{tests: 1, family: true, newOne: true, changes: map[string]string{"test_a": "modified", "test_b": "sibling"}},
		},
		"the second of a pair changed": {
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) == 3\n",
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) > 1\n",
			report{tests: 1, family: true, newOne: true, changes: map[string]string{"test_a": "sibling", "test_b": "modified"}},
		},
		"the finding about the pair was there": {
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) > 1\n",
			head + "def test_a():\n    assert bump(1) < 4\ndef test_b():\n    assert bump(2) > 1\n",
			report{tests: 1, family: true, changes: map[string]string{"test_a": "modified", "test_b": "sibling"}},
		},
		"a test of another function changed": {
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) > 1\ndef test_c():\n    assert other(1) == 2\n",
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) > 1\ndef test_c():\n    assert other(2) == 4\n",
			report{tests: 1, changes: map[string]string{"test_c": "modified"}},
		},
		// Before, no common value was found, which does not prove that none exists.
		"the third case went away": {
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) > 1\ndef test_c():\n    assert bump(7) == 8\n",
			head + "def test_a():\n    assert bump(1) < 3\ndef test_b():\n    assert bump(2) > 1\n",
			report{family: true, changes: map[string]string{"test_a": "sibling", "test_b": "sibling"}},
		},
		"a helper in the file changed": {
			head + helper("n + 1") + "def test_calls():\n    assert helper(1) == 2\ndef test_not():\n    assert True\n",
			head + helper("n + 2") + "def test_calls():\n    assert helper(1) == 2\ndef test_not():\n    assert True\n",
			report{tests: 1, changes: map[string]string{"test_calls": "dependency"}},
		},
		"a helper in the file only moved": {
			head + helper("n + 1") + "def test_calls():\n    assert helper(1) == 2\n",
			head + "\n# a remark\n\n" + helper("n + 1") + "def test_calls():\n    assert helper(1) == 2\n",
			report{changes: map[string]string{}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			scanRevisions(t, map[string]string{"lib.py": lib, "test_a.py": tc.before}, map[string]string{"test_a.py": tc.after})
			r := scanCurrent(t, engine.Options{Base: "HEAD", Diagnostics: true})
			if r.Run.Tests != tc.want.tests {
				t.Errorf("%d tests are counted, want %d", r.Run.Tests, tc.want.tests)
			}
			changes := map[string]string{}
			for _, d := range r.Diagnostics {
				changes[d.Test] = d.Change
			}
			for _, test := range []string{"test_same", "test_edit", "test_a", "test_b", "test_c", "test_calls", "test_not"} {
				if changes[test] != tc.want.changes[test] {
					t.Errorf("%s is %q, want %q", test, changes[test], tc.want.changes[test])
				}
			}
			family, newOne := false, false
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T308" {
						family, newOne = true, r.IsNewFinding(g, f.ID)
					} else if g.Change == "sibling" && f.Rule.Scope == "test" && f.Rule.ID != "T633" { // T633 asks about the whole file
						t.Errorf("%s did not change and is reported by %s", g.Test, f.Rule.ID)
					}
				}
			}
			if family != tc.want.family || newOne != tc.want.newOne {
				t.Errorf("the finding about the pair: there %v, new %v; want %v, %v", family, newOne, tc.want.family, tc.want.newOne)
			}
			if slices.ContainsFunc(r.Resolved, func(f engine.ResolvedFinding) bool { return tc.want.changes[f.Test] != "modified" }) {
				t.Errorf("a finding of a test that did not change is called resolved: %+v", r.Resolved)
			}
		})
	}
}
