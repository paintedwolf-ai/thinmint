package main

import (
	"encoding/json"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/evaluation"
)

// strengthened reproduces the pair definition from scan output alone: a
// paired declaration with a delta, a production change, no removed check
// and at least one added check.
func strengthened(u evaluation.Unit) bool {
	return u.Delta != nil && u.Delta.SourcesChanged && u.Delta.Removed == 0 && u.Delta.Added > 0
}

func reportOf(t *testing.T, o engine.Options) (*evaluation.PairReport, []evaluation.Unit) {
	t.Helper()
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	o.Severity, o.All = "low", true
	r, err := engine.Scan(plan, o)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var out evaluation.PairReport
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return &out, r.Inventory
}

func TestStrengthenedPairsScoreFromTwoReports(t *testing.T) {
	r := newFixtureRepo(t)
	lib := func(n string) string {
		return "def bump(x):\n    return x + " + n + "\n\ndef tag(text):\n    return str(text + '!')\n"
	}
	tests := func(rows, constant, rewrite, extra string) string {
		return "from lib import bump, tag\n\ndef test_rows():\n" + rows + "    for item in rows:\n        assert item\n" +
			"\ndef test_constant():\n    assert bump(1) == 2\n    x = bump(1)\n    assert x == x\n" + constant +
			"\ndef test_rewrite():\n    assert bump(2) == " + rewrite + "\n" + extra
	}
	history := []struct {
		name  string
		files map[string]string
		want  map[string]bool // declarations expected to form pairs
	}{
		{"base", map[string]string{"lib.py": lib("1"), "test_rows.py": tests("", "", "3", ""), "test_broken.py": "def test_broken():\n    assert bump(1) == 2\n"}, nil},
		// A guard before the loop closes the zero-iteration path. The
		// constant comparison persists after an unrelated added check.
		{"strengthen", map[string]string{"lib.py": lib("2"), "test_rows.py": tests("    assert rows\n", "    assert bump(5) == 6\n", "3", "")}, map[string]bool{"test_rows": true, "test_constant": true}},
		// Adding a new test is no strengthening of an existing one.
		{"new test", map[string]string{"lib.py": lib("3"), "test_rows.py": tests("    assert rows\n", "    assert bump(5) == 6\n", "3", "\ndef test_new():\n    assert bump(0) == 3\n")}, map[string]bool{}},
		// Rewriting an expected value removes a check.
		{"rewrite", map[string]string{"lib.py": lib("4"), "test_rows.py": tests("    assert rows\n", "    assert bump(5) == 6\n", "6", "\ndef test_new():\n    assert bump(0) == 4\n")}, map[string]bool{}},
		// Strengthening without any production change is excluded.
		{"tests only", map[string]string{"test_rows.py": tests("    assert rows\n", "    assert bump(5) == 9\n    assert bump(6) == 10\n", "6", "\ndef test_new():\n    assert bump(0) == 4\n")}, map[string]bool{}},
		// Parse loss in the parent declaration prevents a pair after the fix.
		{"break", map[string]string{"lib.py": lib("5"), "test_broken.py": "def test_broken():\n    assert bump(1) == 6\n    assert (\n"}, map[string]bool{}},
		{"fix", map[string]string{"lib.py": lib("6"), "test_broken.py": "def test_broken():\n    assert bump(1) == 6\n    assert bump(2) == 8\n"}, map[string]bool{}},
	}
	var commits []string
	for _, step := range history {
		commits = append(commits, r.commit(step.files))
	}
	reports := map[string]*evaluation.PairReport{}
	var pairs []evaluation.Pair
	for i := 1; i < len(history); i++ {
		parent, commit := commits[i-1], commits[i]
		_, units := reportOf(t, engine.Options{At: commit, Base: parent})
		got := map[string]bool{}
		for _, u := range units {
			if strengthened(u) {
				got[u.Declaration] = true
				pairs = append(pairs, evaluation.Pair{Lineage: "fixture", Repository: "fixture", Language: u.Language, Commit: commit, Parent: parent, Path: u.Path, Declaration: u.Declaration, Delta: *u.Delta, Before: parent, After: commit})
			}
		}
		if len(got) != len(history[i].want) {
			t.Errorf("%s: pairs %v, want %v", history[i].name, got, history[i].want)
		}
		for d := range history[i].want {
			if !got[d] {
				t.Errorf("%s: missing pair %s", history[i].name, d)
			}
		}
		for _, oid := range []string{parent, commit} {
			if reports[oid] == nil {
				reports[oid], _ = reportOf(t, engine.Options{At: oid})
			}
		}
	}
	scores, err := evaluation.ScorePairs(pairs, func(oid string) (*evaluation.PairReport, error) { return reports[oid], nil })
	if err != nil {
		t.Fatal(err)
	}
	py := scores.Surfaces[0].Lineages[0]
	if py.Pairs != 2 || py.Flagged != 2 || py.Matched != 1 {
		t.Fatalf("want two flagged pairs with one matched, got %+v", py.Outcome)
	}
	// Confirm which pair matched and why: T621 at the parent loop is absent
	// after the guard, while the constant comparison keeps its finding.
	rules := func(rep *evaluation.PairReport, decl string) map[string]bool {
		out := map[string]bool{}
		for _, g := range rep.Groups {
			if g.Test == decl {
				for _, f := range g.Findings {
					out[f.Rule.ID] = true
				}
			}
		}
		return out
	}
	if !rules(reports[commits[0]], "test_rows")["T621"] || rules(reports[commits[1]], "test_rows")["T621"] {
		t.Errorf("T621 should report on the parent loop and clear after the guard")
	}
	if !rules(reports[commits[0]], "test_constant")["T601"] || !rules(reports[commits[1]], "test_constant")["T601"] {
		t.Errorf("T601 should persist across the unrelated strengthening")
	}
}
