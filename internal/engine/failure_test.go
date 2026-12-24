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

const callsTemplate = `schema: thinmint.rules/v1
rules:
  - id: XCall
    title: A pure call
    scope: test
    severity: low
    claim: cannot_fail
    gate: true
    select:
      from: test.operations
      as: op
      where:
        %s
    witness: source_span
    risk: Test risk.
    advice: Test advice.
`

// Break either the graph walk or a fact reached by the rule.
var defects = map[string]func(*graph.Test){
	"":              func(*graph.Test) {},
	"in the graph":  func(t *graph.Test) { t.Operations[0].Effects = []*graph.Effect{nil} },
	"asked by rule": func(t *graph.Test) { t.Operations[0].Pure = false },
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
	// Simulate a bad fact signature. Only a non-pure call needs this alternative.
	registry := Registry()
	registry.Facts["same_target"] = []string{"Operation"}
	rules := fmt.Sprintf(callsTemplate, `any:
          - fact: [pure, op]
          - fact: [same_target, op]`)
	return analyzedWith(t, registry, rules, tests, previous)
}

func analyzedWith(t *testing.T, registry query.Registry, rules string, tests, previous []*graph.Test) *Report {
	t.Helper()
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, registry)
	if err != nil {
		t.Fatal(err)
	}
	r := &Report{baseFindingIDs: map[string]bool{}, unprovenNew: map[string]bool{}, Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}
	current := &snapshot{selected: map[string]bool{"test_x.py": true}, files: map[string]string{"test_x.py": "new"}}
	var old *snapshot
	paired := map[*graph.Test]*graph.Test{}
	var opts Options
	if previous != nil {
		r.Run.Base = "base"
		opts.Base = "base"
		old = &snapshot{files: map[string]string{"test_x.py": "old"}}
		for i, prev := range previous {
			paired[tests[i]] = prev
		}
	}
	r.analyze(plan, opts, current, old, tests, previous, paired, nil, false)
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

// In changed mode, an added finding gates, a pre-existing finding does not, and
// a finding whose base comparison hit a defect stays visible without gating.
func TestFindingBeforeADefectStandsButCannotGate(t *testing.T) {
	makeBase := func(broken string) []*graph.Test {
		prev := revision(1, broken)
		// test_a (line 10) and test_b (line 20) had no finding in base (added in current);
		// test_c (line 30) already had the finding in base (pre-existing).
		prev[0].Operations = nil
		if broken == "" {
			prev[1].Operations = nil
		}
		return prev
	}
	whole := analyzed(t, revision(2, ""), makeBase(""))
	for broken := range defects {
		t.Run(broken, func(t *testing.T) {
			r := analyzed(t, revision(2, ""), makeBase(broken))
			if found(r) != "test_a test_b test_c" {
				t.Fatalf("found %q, want all three", found(r))
			}
			// Pre-existing test_c (line 30) never gates in changed mode; when base
			// is broken on test_b (line 20), test_b is undecidable and cannot gate.
			stopped := []int{30}
			if broken != "" {
				stopped = []int{20, 30}
			}
			standsWithoutGate(t, r, whole, stopped...)
		})
	}
}

// standsWithoutGate compares what was found with a run without a defect. The
// tests at these lines were stopped, and only the others may fail the gate.
func standsWithoutGate(t *testing.T, r, whole *Report, stopped ...int) {
	t.Helper()
	var gated, want []int
	for i, g := range r.Groups {
		for j, f := range g.Findings {
			w := whole.Groups[i].Findings[j]
			if f.ID != w.ID || f.Span != w.Span || f.Evidence != w.Evidence || !reflect.DeepEqual(f.Witness, w.Witness) || !reflect.DeepEqual(f.Proof, w.Proof) {
				t.Errorf("%s: %+v, want %+v", g.Test, f, w)
			}
			if !slices.Contains(stopped, f.Span.Line) {
				want = append(want, f.Span.Line)
			}
		}
	}
	for _, f := range r.GateFindings(r.Run.Base != "") {
		gated = append(gated, f.Span.Line)
	}
	slices.Sort(gated)
	slices.Sort(want)
	if len(want) == 0 || !slices.Equal(gated, want) {
		t.Errorf("findings at lines %v fail the gate, want %v", gated, want)
	}
}

// Tests of one function and rows of one table are compared after their own rules
// have run. A fact that lacks a parameter stands for a defect in that step.
func TestDefectInAComparisonOfTestsCannotGate(t *testing.T) {
	const together = `  - id: XTogether
    title: Compares tests
    scope: %s
    severity: low
    claim: admits
    select:
      from: %s
      as: group
      where:
        exists:
          from: group.pairs
          as: pair
          where:
            fact: [%s]
    witness: case_matrix
    risk: Test risk.
    advice: Test advice.
`
	callsRule := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	sound, broken := Registry(), Registry()
	broken.Facts["same_operation"] = []string{"Case"}
	for scope, c := range map[string]struct {
		from  string
		join  func(b, c *graph.Test)
		lines []int
	}{
		"family": {"families", func(b, c *graph.Test) {
			for _, x := range []*graph.Test{b, c} {
				x.Checks = []*graph.Check{{Span: x.Span, Kind: "equal", Operands: []*graph.Value{{Kind: "call", Name: "load"}, {Kind: "number", Raw: "1"}}}}
			}
		}, []int{20, 30}},
		"table": {"tables", func(b, c *graph.Test) {
			b.Parameters, c.Parameters = []*graph.Value{{Kind: "number", Raw: "1"}}, []*graph.Value{{Kind: "number", Raw: "2"}}
			b.Name, c.Name, c.Span = "test_b[1]", "test_b[2]", b.Span
			c.Operations[0].Span = b.Span
		}, []int{20}},
	} {
		t.Run(scope, func(t *testing.T) {
			tests := func() []*graph.Test {
				out := revision(1, "")
				c.join(out[1], out[2])
				return out
			}
			whole := analyzedWith(t, sound, callsRule+fmt.Sprintf(together, scope, c.from, "same_operation, pair.left, pair.right"), tests(), nil)
			if len(whole.Run.Errors) != 0 || len(whole.GateFindings(false)) != 3 {
				t.Fatalf("without a defect: errors %v, gate %v", whole.Run.Errors, whole.GateFindings(false))
			}
			r := analyzedWith(t, broken, callsRule+fmt.Sprintf(together, scope, c.from, "same_operation, pair.left"), tests(), nil)
			if len(r.Run.Errors) != 1 || !strings.Contains(r.Run.Errors[0].Reason, "comparing the ") || found(r) != found(whole) {
				t.Fatalf("errors %v, found %q, want one error of the comparison and %q", r.Run.Errors, found(r), found(whole))
			}
			standsWithoutGate(t, r, whole, c.lines...)
		})
	}
}
