package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

const callsRule = `schema: thinmint.rules/v1
rules:
  - id: XCall
    title: Call in a test that does not fail by itself
    scope: test
    severity: low
    claim: cannot_fail
    gate: true
    select:
      from: test.operations
      as: op
      where:
        not:
          fact: [explicit_failure, test]
    witness: source_span
    risk: Test risk.
    advice: Test advice.
`

// A graph that the engine cannot walk stands for any defect in it.
var defects = map[string]func(*graph.Test){
	"":              func(*graph.Test) {},
	"in the graph":  func(t *graph.Test) { t.Operations[0].Effects = []*graph.Effect{nil} },
	"asked by rule": func(t *graph.Test) { t.Paths[0].Exits = []*graph.Exit{nil} },
}

func revision(hash byte, broken string) []*graph.Test {
	var out []*graph.Test
	for i, name := range []string{"test_a", "test_b", "test_c"} {
		at := graph.Span{Path: "test_x.py", Line: 10 * (i + 1), Start: 100 * (i + 1), End: 100*(i+1) + 50}
		out = append(out, &graph.Test{Name: name, Lang: "py", Span: at, DeclarationHash: [32]byte{hash}, Paths: []*graph.Path{{}},
			Operations: []*graph.Operation{{Name: "load", Span: at, Pure: true}}})
	}
	defects[broken](out[1])
	return out
}

func analyzed(t *testing.T, tests, previous []*graph.Test) *Report {
	t.Helper()
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(callsRule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	r := &Report{baseFindingIDs: map[string]bool{}, unprovenNew: map[string]bool{}, Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}
	current := &snapshot{selected: map[string]bool{"test_x.py": true}, files: map[string]string{"test_x.py": "new"}}
	var old *snapshot
	paired := map[*graph.Test]*graph.Test{}
	if previous != nil {
		old = &snapshot{files: map[string]string{"test_x.py": "old"}}
		for i, prev := range previous {
			paired[tests[i]] = prev
		}
	}
	r.analyze(plan, Options{}, current, old, tests, previous, paired, nil, false)
	return r
}

func found(r *Report) string {
	var out []string
	for _, g := range r.Groups {
		if len(g.Findings) > 0 {
			out = append(out, g.Test)
		}
	}
	return strings.Join(out, " ")
}

func TestDefectIsAnErrorOfItsTest(t *testing.T) {
	for broken := range defects {
		t.Run(broken, func(t *testing.T) {
			r := analyzed(t, revision(1, broken), nil)
			if broken == "" {
				if found(r) != "test_a test_b test_c" || len(r.Run.Errors) != 0 {
					t.Fatalf("found %q, errors %v", found(r), r.Run.Errors)
				}
				return
			}
			if found(r) != "test_a test_c" {
				t.Errorf("found %q, want the tests beside it", found(r))
			}
			if e := r.Run.Errors; len(e) != 1 || e[0].Path != "test_x.py" || !strings.HasPrefix(e[0].Reason, "test_b (line 20)") || !strings.Contains(e[0].Reason, ".go:") {
				t.Errorf("errors %v, want one that names the test and the place of the defect", e)
			}
			if r.Run.Tests != 3 {
				t.Errorf("%d tests, want 3", r.Run.Tests)
			}
		})
	}
}

// What a defect hid is neither gone nor new.
func TestDefectLeavesTheComparisonOpen(t *testing.T) {
	for broken := range defects {
		t.Run(broken, func(t *testing.T) {
			now := analyzed(t, revision(2, broken), revision(1, ""))
			if len(now.Resolved) != 0 {
				t.Errorf("resolved %v", now.Resolved)
			}
			base := analyzed(t, revision(2, ""), revision(1, broken))
			unproven := map[string]bool{}
			for _, g := range base.Groups {
				for _, f := range g.Findings {
					unproven[g.Test] = base.unprovenNew[f.ID]
				}
			}
			if want := (map[string]bool{"test_a": false, "test_b": broken != "", "test_c": false}); fmt.Sprint(unproven) != fmt.Sprint(want) {
				t.Errorf("not known to be new: %v, want %v", unproven, want)
			}
			// The rules about what changed read both revisions, so they fail as well.
			inBaseOnly := 0
			for _, e := range base.Run.Errors {
				reason, was := strings.CutPrefix(e.Reason, inBase)
				if was {
					inBaseOnly++
				}
				if !strings.HasPrefix(reason, "test_b (line 20)") {
					t.Errorf("error of another test: %v", e)
				}
			}
			if broken != "" && inBaseOnly != 1 || broken == "" && len(base.Run.Errors) != 0 {
				t.Errorf("errors %v", base.Run.Errors)
			}
		})
	}
}

// The rules of the test are done when the comparison with the base fails. What
// they found is the same as without a defect, and it fails no gate.
func TestFindingBeforeADefectStandsButCannotGate(t *testing.T) {
	whole := analyzed(t, revision(2, ""), revision(1, ""))
	for broken := range defects {
		t.Run(broken, func(t *testing.T) {
			r := analyzed(t, revision(2, ""), revision(1, broken))
			if found(r) != "test_a test_b test_c" {
				t.Fatalf("found %q, want all three", found(r))
			}
			for i, g := range r.Groups {
				for j, f := range g.Findings {
					want := whole.Groups[i].Findings[j]
					if f.ID != want.ID || f.Span != want.Span || f.Evidence != want.Evidence || !reflect.DeepEqual(f.Witness, want.Witness) || !reflect.DeepEqual(f.Proof, want.Proof) {
						t.Errorf("%s: %+v, want %+v", g.Test, f, want)
					}
				}
			}
			want := 3
			if broken != "" {
				want = 2
			}
			gated := r.GateFindings(false)
			if len(gated) != want || slices.ContainsFunc(gated, func(f Finding) bool { return broken != "" && f.Span.Line == 20 }) {
				t.Errorf("%d findings fail the gate, want %d without test_b: %+v", len(gated), want, gated)
			}
		})
	}
}
