package conformance_test

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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
	files := map[string]string{}
	for path, text := range ex.Files {
		files[query.NormalizeExamplePath(path)] = text
	}
	last, err := readCore(files)
	if err != nil {
		return "error", err.Error()
	}
	rep, err := engine.TestRuleExamples(&plan, engine.Options{AllLanguages: true})
	switch {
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
	type sum struct{ holds, unknown, wrong, matches, found int }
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
			if ex.Expect == "match" {
				totals[key].matches++
				if got == "match" || got == "evidence_mismatch" {
					totals[key].found++
				}
			}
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
		all = sum{holds: all.holds + n.holds, unknown: all.unknown + n.unknown, wrong: all.wrong + n.wrong}
		switch surface, _, _ := strings.Cut(key, " "); {
		case n.matches == 0:
			t.Logf("%s: no example expects a match", key)
		case n.found == 0 && finished[surface]:
			t.Errorf("%s: no example matches, so its controls show nothing", key)
		}
		if n.unknown+n.wrong > 0 {
			t.Logf("%s: %d hold, %d unknown, %d wrong", key, n.holds, n.unknown, n.wrong)
		}
	}
	slices.Sort(lines)
	t.Logf("%s examples: %d hold, %d are unknown, %d are wrong\n%s", only, all.holds, all.unknown, all.wrong, strings.Join(lines, "\n"))
}
