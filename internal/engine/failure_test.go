package engine

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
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
	const path = "test_x.py"
	if previous == nil {
		return evaluateRows(t, plan, Options{}, path, tests)
	}
	r := newReport(plan.Digest)
	r.Run.Base = "base"
	current := &snapshot{selected: map[string]bool{path: true}, files: map[string]string{path: "new"}}
	old := &snapshot{files: map[string]string{path: "old"}}
	paired := map[*graph.Test]*graph.Test{}
	for i, prev := range previous {
		paired[tests[i]] = prev
	}
	r.compareFile(plan, Options{Base: "base"}, current, old, path, tests, priorEvidence{tests: previous, paired: paired})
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

// A missing declaration is not proof of addition when the read failed.
// A readable sibling can still prove that its own finding is new.
func TestUnpairedAfterBaseFailure(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		phase   string
		removed bool
		errors  int
		gated   []int
	}{
		{"complete", false, 0, []int{10}},
		{"discovery", false, 1, nil},
		{"lowering", false, 1, []int{20}},
		{"complete", true, 0, []int{10}},
		{"discovery", true, 1, nil},
		{"lowering", true, 1, nil},
	} {
		t.Run(fmt.Sprintf("%s/removed=%t", tc.phase, tc.removed), func(t *testing.T) {
			const path = "test_x.py"
			origin := path
			if tc.removed {
				origin = "test_prior.py"
			}
			tests := revision(2, "")[:1]
			current := &snapshot{selected: map[string]bool{path: true}, files: map[string]string{path: "new"}}
			current.read = func(_ string, _ graphlower.Consumer) ([]*graph.Test, error) { return tests, nil }
			old := &snapshot{files: map[string]string{origin: "old"}, tracked: map[string]bool{origin: true}}
			failed := tc.phase == "discovery"
			old.failed = func() map[string]error {
				if failed {
					return map[string]error{origin: fmt.Errorf("base failure")}
				}
				return nil
			}
			var before []*graph.Test
			if tc.phase == "lowering" {
				tests = revision(2, "")[:2]
				before = revision(1, "")[1:]
				for _, prior := range before {
					prior.Path = origin
				}
				before[0].Operations = nil
				before[1].Fail()
			}
			old.read = func(file string, _ graphlower.Consumer) ([]*graph.Test, error) {
				if file != origin {
					return nil, nil
				}
				failed = tc.phase != "complete"
				return before, nil
			}

			r := newReport(plan.Digest)
			r.Run.Base = "base"
			if err := r.analyzeFiles(plan, Options{Base: "base", Workers: 1}, current, old, matchFiles(old, current)); err != nil {
				t.Fatal(err)
			}
			r.Run.recordErrors(current, old)
			if len(r.Groups) != len(tests) || len(r.Groups[0].Findings) != 1 || len(r.Run.Errors) != tc.errors {
				t.Fatalf("groups %v, errors %v", r.Groups, r.Run.Errors)
			}
			g := r.Groups[0]
			if g.AmbiguousBase != (tc.errors > 0) || r.IsNewFinding(g, g.Findings[0].ID) != (tc.errors == 0) {
				t.Fatalf("incorrect base status for %s: %+v", g.Test, g)
			}
			var gated []int
			for _, f := range r.GateFindings(true) {
				gated = append(gated, f.Span.Line)
			}
			if !slices.Equal(gated, tc.gated) {
				t.Errorf("gated lines %v, want %v", gated, tc.gated)
			}
		})
	}
}

// Keep the invalid lookup confined to this test's own validated tables.
func recoveryTables(t *testing.T) (*frameworks.Set, func()) {
	t.Helper()
	set, err := frameworks.Load("../frameworks/tables")
	if err != nil {
		t.Fatal(err)
	}
	return set, func() {
		for _, table := range set.Tables() {
			for _, row := range table.Lifecycle["setup_module"] {
				row.Convention.Escape = "missing"
			}
		}
	}
}

// A surviving target must not certify either outcome when another file in
// its example failed. Exercise the real discovery recovery boundary.
func TestChangeExampleRecovery(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- id: Removed
  title: Removed check
  scope: change
  severity: low
  claim: cannot_fail
  select:
    from: change.removed
    as: prior
    where: {fact: [same, prior, prior]}
  witness: revision_pair
  risk: A former protection was removed.
  advice: Check the earlier condition.
`
	plan, err := query.Compile([]query.Source{{Name: "removed.yaml", Data: []byte(rule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	const target = "test_value.py::test_value"
	checked := map[string]string{
		"test_z.py":     "def setup_module(): pass\n",
		"test_value.py": "def test_value(): assert True\n",
		"test_a.py":     "def setup_module(): pass\n",
	}
	empty := map[string]string{"test_value.py": "def test_value(): pass\n"}
	clean := map[string]string{"test_value.py": checked["test_value.py"]}
	plan.Rules[0].Examples = []query.Example{
		{Name: "remove", Surface: "py", Expect: "match", Target: target, Before: checked, Files: empty},
		{Name: "add", Surface: "py", Expect: "clear", Target: target, Before: empty, Files: checked},
		{Name: "clean", Surface: "py", Expect: "match", Target: target, Before: clean, Files: empty},
	}
	set, breakSetupModule := recoveryTables(t)
	run := func() *ExampleTestReport {
		t.Helper()
		rep, err := TestRuleExamples(plan, Options{Frameworks: set})
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	if rep := run(); rep.Passed != 3 || len(rep.Failures) != 0 || !slices.Contains(rep.Coverage[0].Supported, "py") {
		t.Fatalf("valid pair: %+v", rep)
	}

	breakSetupModule()
	rep := run()
	if rep.Passed != 1 || len(rep.Failures) != 2 || slices.Contains(rep.Coverage[0].Supported, "py") {
		t.Fatalf("recovered pair: %+v", rep)
	}
	if rep.Failures[0].Example != "remove" || rep.Failures[1].Example != "add" {
		t.Fatalf("failure escaped its example: %+v", rep.Failures)
	}
	for _, f := range rep.Failures {
		detail, base := strings.CutPrefix(f.Detail, inBase)
		if f.Got != "error" || base != (f.Example == "remove") || f.Observed != "" {
			t.Errorf("wrong side or verdict: %+v", f)
		}
		if a, z := strings.Index(detail, "test_a.py"), strings.Index(detail, "test_z.py"); a < 0 || z <= a {
			t.Errorf("missing or unordered file errors: %v", f)
		}
	}
}

// A defect while identifying declarations cannot be attributed to one test.
func TestFileDefectPreservesIndependentFindings(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	const broken = "test_broken.py"
	current := &snapshot{selected: map[string]bool{broken: true, "test_x.py": true}}
	current.read = func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
		live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
		tests := revision(1, "")
		if path == broken {
			tests[0].Path, tests[0].Operations[0].Path = path, path
			if err := consume([]graphlower.DeclarationRows{{Tests: tests[:1]}}, live); err != nil {
				return nil, err
			}
			if err := consume([]graphlower.DeclarationRows{{Index: 1, Tests: []*graph.Test{nil}}}, live); err != nil {
				return nil, err
			}
			return nil, nil
		}
		if err := consume([]graphlower.DeclarationRows{{Tests: tests}}, live); err != nil {
			return nil, err
		}
		return nil, nil
	}
	r := newReport(plan.Digest)
	if err := r.analyzeFiles(plan, Options{Workers: 2}, current, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(r.Run.Errors) != 1 || r.Run.Errors[0].Path != broken || r.Run.Tests != 3 {
		t.Fatalf("tests=%d errors=%v", r.Run.Tests, r.Run.Errors)
	}
	gated := r.GateFindings(false)
	if len(gated) != 3 || slices.ContainsFunc(gated, func(f Finding) bool { return f.Span.Path != "test_x.py" }) {
		t.Fatalf("unexpected blockers: %v", gated)
	}
}

func TestFullScanLateDeclarations(t *testing.T) {
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(fmt.Sprintf(callsTemplate, "fact: [pure, op]"))}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for broken, wantGate := range map[string]int{"": 1, "in the graph": 0} {
		tests := revision(1, broken)
		path := tests[0].Path
		for _, test := range tests {
			test.Name = "same"
		}
		for _, index := range []int{0, 2} {
			tests[index].Cost.Limits = []string{graph.WorkLimit}
			tests[index].Unresolvable(graph.WorkLimit)
		}
		current := &snapshot{}
		opts := Options{Diagnostics: true}
		current.read = func(file string, consume graphlower.Consumer) ([]*graph.Test, error) {
			live := &graphlower.Retention{Path: file, Limit: graph.FileLimit}
			// The still-pending child is delivered on the second pass.
			if err := consume([]graphlower.DeclarationRows{{Index: 0, Tests: tests[:1]}, {Index: 2, Tests: tests[2:]}}, live); err != nil {
				return nil, err
			}
			if err := consume([]graphlower.DeclarationRows{{Index: 1, Tests: tests[1:2]}}, live); err != nil {
				return nil, err
			}
			return nil, nil
		}
		got, lost, err := current.fullFile(path, plan, opts)
		if err != nil || lost || got == nil {
			t.Fatalf("lost=%t err=%v", lost, err)
		}
		labels := []string{"same", "same #2", "same #3"}
		if len(got.failed) != 0 || len(got.Diagnostics) != len(labels) || got.Run.Truncated != 2 || len(got.GateFindings(false)) != wantGate || len(got.Run.Errors) != 1-wantGate || len(got.Groups) != 2+wantGate {
			t.Fatalf("unexpected late row results %q: run=%+v diagnostics=%+v gate=%v", broken, got.Run, got.Diagnostics, got.GateFindings(false))
		}
		cuts := got.Run.cuts[graph.WorkLimit]
		next := 0
		for i, name := range labels {
			d := got.Diagnostics[i]
			if d.Test != name || d.Declaration != tests[i].Span {
				t.Fatalf("diagnostic %d: %+v", i, d)
			}
			id := digest(digest(path, "same"), "duplicate", fmt.Sprintf("%x", tests[i].DeclarationHash), fmt.Sprint(i+1))
			if cuts == nil || cuts.tests[id] != (i != 1) {
				t.Fatalf("work limit position %d: %v", i, cuts)
			}
			if i == 1 && broken != "" {
				continue
			}
			g := got.Groups[next]
			next++
			if g.Test != name || g.Declaration != tests[i].Span || g.ID != id || len(g.Findings) != 1 || g.Findings[0].ID != digest("XCall", id, digest("op", "load", "")) {
				t.Fatalf("group %d: %+v", i, g)
			}
		}
	}
}
