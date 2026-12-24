package conformance_test

import (
	"fmt"
	"maps"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// finished lists the live surfaces whose obligations must hold.
var finished = func() map[string]bool {
	waiting := map[string]bool{}
	for _, w := range language.Waiting() {
		waiting[w.Name] = true
	}
	out := map[string]bool{}
	for _, s := range language.Surfaces() {
		if !waiting[s.Name] {
			out[s.Name] = true
		}
	}
	return out
}()

// reading is what lowering gave for the files of one case.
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
	scan := lifecycle.New(program, set, support)
	l := lower.New(program, set, scan)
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

// answer evaluates one conformance case through engine.TestRuleExamples and
// returns the outcome, failure detail, and lowered reading diagnostics.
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
	r, _ = readCore(c.files)
	rep, err := engine.TestRuleExamples(&plan, engine.Options{Rules: []string{rule}})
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
