package conformance_test

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// exemplified runs one example of a rule through the common tree.
func exemplified(plan query.Plan, rule query.Rule, ex query.Example) (got, detail string) {
	defer func() {
		if at := recover(); at != nil {
			got, detail = "panic", fmt.Sprint(at)
		}
	}()
	rule.Examples = []query.Example{ex}
	plan.Rules = []query.Rule{rule}
	var last *reading
	var before string
	rep, err := engine.TestRuleExamples(&plan, engine.Options{Front: func(files map[string]string) (map[string][]*graph.Test, error) {
		r, err := readCore(files)
		if err != nil {
			return nil, err
		}
		last, before = r, factsOf(r.tests)
		return r.tests, nil
	}})
	switch {
	case last != nil && factsOf(last.tests) != before:
		return "changed facts", "answering the rule wrote into the facts"
	case err != nil:
		return "error", err.Error()
	case len(rep.Failures) == 0:
		return ex.Expect, ""
	}
	return rep.Failures[0].Got, rep.Failures[0].Detail + " [" + last.reasons() + "]"
}

// TestExamplesThroughCommonTree runs the examples of every rule through the
// common tree. All of them must hold on a finished surface. Set
// THINMINT_CORE_SURFACE to list what does not hold on another one.
func TestExamplesThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	only := os.Getenv("THINMINT_CORE_SURFACE")
	type sum struct{ holds, unknown, wrong int }
	totals := map[string]*sum{}
	var lines []string
	for _, rule := range plan.Rules {
		for _, ex := range rule.Examples {
			if only != "" && ex.Surface != only || only == "" && !finished[ex.Surface] {
				continue
			}
			key := ex.Surface + " " + rule.ID
			if totals[key] == nil {
				totals[key] = &sum{}
			}
			got, detail := exemplified(plan, rule, ex)
			kind := "wrong"
			switch {
			case detail == "" && got == ex.Expect:
				totals[key].holds++
				continue
			case got == "unknown":
				kind = "unknown"
				totals[key].unknown++
			default:
				totals[key].wrong++
			}
			lines = append(lines, fmt.Sprintf("%s %s %s: got %s, want %s; %s", kind, key, ex.Name, got, ex.Expect, detail))
			if finished[ex.Surface] {
				t.Errorf("%s", lines[len(lines)-1])
			}
		}
	}
	all := sum{}
	for _, key := range slices.Sorted(maps.Keys(totals)) {
		n := totals[key]
		all = sum{all.holds + n.holds, all.unknown + n.unknown, all.wrong + n.wrong}
		if n.unknown+n.wrong > 0 {
			t.Logf("%s: %d hold, %d unknown, %d wrong", key, n.holds, n.unknown, n.wrong)
		}
	}
	slices.Sort(lines)
	t.Logf("%s examples: %d hold, %d are unknown, %d are wrong\n%s", only, all.holds, all.unknown, all.wrong, strings.Join(lines, "\n"))
}
