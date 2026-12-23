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
		for _, t := range tests {
			if len(t.Unknowns) == 0 && slices.ContainsFunc(t.Paths, func(p *graph.Path) bool { return p.Unknown }) {
				return nil, fmt.Errorf("%s: a path of %s is unknown without a reason", tree.Path(), t.Path)
			}
		}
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

// knownWrong is the one case with a wrong certain answer, until the index of the
// project says which patches outlast a test (#192). No scan asks the common tree yet.
const knownWrong = "patch-by-shared-fixture/py/unknown"

// tally counts the cases of a surface, and the pairs of which every case holds.
type tally struct{ pairs, held, holds, waits, unknown, wrong int }

// TestPairsThroughCommonTree runs the pairs of each surface through the
// parser, the resolver, the tables, discovery and lowering. An answer that is
// unknown where the source settles it is counted apart from a wrong one, and one that
// the pair says it waits for apart from both. Cases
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
				got, detail, r := answer(plan, p, &c)
				msg, kind := c.judgeWaiting(got, detail), "wrong"
				switch {
				case o.file+"/"+p.Surface+"/"+name == knownWrong:
					if msg == "" {
						t.Errorf("%s holds now, so it is no known wrong answer", knownWrong)
					}
					sum.waits++
					continue
				case msg == "" && c.Waits != "":
					sum.waits++
					continue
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
		t.Logf("%s: %d of %d pairs hold; of the cases %d hold, %d wait, %d are unknown, %d are wrong", s, n.held, n.pairs, n.holds, n.waits, n.unknown, n.wrong)
		if finished[s] && n.held != n.pairs {
			t.Errorf("%s: every pair must hold", s)
		}
	}
	t.Logf("%d cases that the adapters get right:\n%s", len(lost), strings.Join(lost, "\n"))
	t.Logf("%d other cases:\n%s", len(others), strings.Join(others, "\n"))
}
