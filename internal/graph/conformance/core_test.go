package conformance_test

import (
	"fmt"
	"maps"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// finished lists the surfaces whose pairs must all hold through the common
// tree.
var finished = map[string]bool{"go": true, "py": true}

// reading is what the common tree gave for the files of one case.
type reading struct {
	tests        map[string][]*graph.Test
	unclassified int
}

func readCore(files map[string]string) (*reading, error) {
	var trees []*syntax.Tree
	support := map[string][]byte{}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		surface, ok := language.ForPath(path)
		if !ok {
			support[path] = []byte(files[path])
			continue
		}
		tree, err := syntax.Parse(path, surface, []byte(files[path]))
		if err != nil {
			return nil, err
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	program := resolve.New(trees, support, set, nil)
	l := lower.New(program, set, support)
	out := &reading{tests: map[string][]*graph.Test{}}
	for _, tree := range trees {
		tests, open, err := l.File(tree)
		if err != nil {
			return nil, err
		}
		out.unclassified += len(open)
		if len(tests) > 0 {
			out.tests[tree.Path()] = tests
		}
	}
	return out, nil
}

// answer is the outcome of one case and what the facts give as unknown.
func answer(plan query.Plan, p pair, c *pairCase) (got, detail string, r *reading) {
	defer func() {
		if at := recover(); at != nil {
			got, detail = "panic", fmt.Sprint(at, "\n", string(debug.Stack()))
		}
	}()
	ex := query.Example{Name: "case", Surface: p.Surface, Expect: c.Expect[0], Files: c.files, Target: p.Target, WitnessValue: c.Value}
	if c.Target != "" {
		ex.Target = c.Target
	}
	rule := p.Rule
	if c.Rule != "" {
		rule = c.Rule
	}
	plan.Rules = slices.Clone(plan.Rules)
	for i := range plan.Rules {
		if plan.Rules[i].ID == rule {
			plan.Rules[i].Examples = []query.Example{ex}
		}
	}
	rep, err := engine.TestRuleExamples(&plan, engine.Options{Rules: []string{rule}, Front: func(files map[string]string) (map[string][]*graph.Test, error) {
		var err error
		if r, err = readCore(files); err != nil {
			return nil, err
		}
		return r.tests, nil
	}})
	if err != nil {
		return "error", err.Error(), r
	}
	if len(rep.Failures) == 0 {
		return c.Expect[0], "", r
	}
	return rep.Failures[0].Got, rep.Failures[0].Detail, r
}

// reasons lists what the tests of a case leave open.
func (r *reading) reasons() string {
	if r == nil {
		return ""
	}
	var out []string
	for _, path := range slices.Sorted(maps.Keys(r.tests)) {
		for _, t := range r.tests[path] {
			for _, u := range t.Unknowns {
				out = append(out, fmt.Sprintf("%s:%d %s", path, u.Site.Line, u.Reason))
			}
		}
	}
	if r.unclassified > 0 {
		out = append(out, fmt.Sprintf("%d declarations that may be tests", r.unclassified))
	}
	slices.Sort(out)
	return strings.Join(slices.Compact(out), "; ")
}

// tally counts the cases of a surface, and the pairs of which every case holds.
type tally struct{ pairs, held, holds, unknown, wrong int }

// TestPairsThroughCommonTree runs the pairs of each surface through the
// parser, the resolver, the tables, discovery and lowering. An answer that is
// unknown where the source settles it is counted apart from a wrong one. Cases
// that the adapters get right are listed first. Set THINMINT_CORE_SURFACE to
// see one surface case by case.
func TestPairsThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	only := os.Getenv("THINMINT_CORE_SURFACE")
	totals := map[string]*tally{}
	var lost, others []string
	for _, o := range loadPairs(t) {
		for _, p := range o.Pairs {
			if only != "" && p.Surface != only || only == "" && !finished[p.Surface] {
				continue
			}
			if totals[p.Surface] == nil {
				totals[p.Surface] = &tally{}
			}
			sum, cases, all := totals[p.Surface], p.cases(), true
			for _, name := range slices.Sorted(maps.Keys(cases)) {
				c := *cases[name]
				c.Fails = "" // an exemption is for the adapters
				got, detail, r := answer(plan, p, &c)
				msg, kind := c.judge(got, detail), "wrong"
				switch {
				case msg == "":
					sum.holds++
					continue
				case got == "unknown":
					sum.unknown++
					kind = "unknown"
				default:
					sum.wrong++
				}
				all = false
				line := fmt.Sprintf("%s %s/%s/%s: %s [%s]", kind, o.file, p.Surface, name, msg, r.reasons())
				if cases[name].Fails == "" {
					lost = append(lost, line)
				} else {
					others = append(others, line)
				}
			}
			sum.pairs++
			if all {
				sum.held++
			}
		}
	}
	for _, s := range slices.Sorted(maps.Keys(totals)) {
		n := totals[s]
		t.Logf("%s: %d of %d pairs hold; of the cases %d hold, %d are unknown, %d are wrong", s, n.held, n.pairs, n.holds, n.unknown, n.wrong)
		if finished[s] && n.held != n.pairs {
			t.Errorf("%s: every pair must hold", s)
		}
	}
	t.Logf("%d cases that the adapters get right:\n%s", len(lost), strings.Join(lost, "\n"))
	t.Logf("%d other cases:\n%s", len(others), strings.Join(others, "\n"))
}

// TestRuleExamplesThroughCommonTree runs the examples of the bundled rules
// through the common tree, and lists those that get another answer than the rule
// states. THINMINT_CORE_SURFACE picks one surface.
func TestRuleExamplesThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	surfaces := []string{"go", "py"}
	if only := os.Getenv("THINMINT_CORE_SURFACE"); only != "" {
		surfaces = []string{only}
	}
	plan.Rules = slices.Clone(plan.Rules)
	total := 0
	for i := range plan.Rules {
		plan.Rules[i].Examples = slices.DeleteFunc(slices.Clone(plan.Rules[i].Examples), func(e query.Example) bool { return !slices.Contains(surfaces, e.Surface) })
		total += len(plan.Rules[i].Examples)
	}
	rep, err := engine.TestRuleExamples(&plan, engine.Options{Front: func(files map[string]string) (map[string][]*graph.Test, error) {
		r, err := readCore(files)
		if err != nil {
			return nil, err
		}
		return r.tests, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	var lost []string
	for _, f := range rep.Failures {
		if f.Example == "" { // a surface without examples, because they were left out
			continue
		}
		lost = append(lost, fmt.Sprintf("%s %s/%s: got %s %s, want %s", f.Surface, f.RuleID, f.Example, f.Got, f.Detail, f.Expect))
	}
	slices.Sort(lost)
	t.Logf("%d of %d examples get another answer:\n%s", len(lost), total, strings.Join(lost, "\n"))
	for _, s := range surfaces {
		if finished[s] && len(lost) > 0 {
			t.Errorf("%s: every example must get the answer its rule states", s)
		}
	}
}
