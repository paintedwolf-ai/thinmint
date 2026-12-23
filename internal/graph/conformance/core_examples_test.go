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
	rep, err := engine.TestRuleExamples(&plan, engine.Options{})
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
				settle(t, rule.ID+" "+ex.Name, true, false, "")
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
				settle(t, rule.ID+" "+ex.Name, false, got == "unknown", lines[len(lines)-1])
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

// waiting lists what the common tree leaves open until after the switch, with the
// reason. It excuses no wrong answer, and it ends when the answer holds.
var waiting = map[string]string{
	"T307 py_boundary_match":                         "after the switch: the type of what a function without a declared type gives",
	"T307 py_boundary_control":                       "after the switch: the type of what a function without a declared type gives",
	"T307 py_suffix_match":                           "after the switch: the type of what a function without a declared type gives",
	"T405 py_nonempty_prefix_control":                "after the switch: the type of what a function without a declared type gives",
	"T602 py_other_value_control":                    "after the switch: a double that the module of the test makes",
	"T602 py_swapped_match":                          "after the switch: a double that the module of the test makes",
	"T621 py_call_match":                             "after the switch: what a method of an unknown value checks",
	"go reaches no longer a member":                  "after the switch: what a member of a struct held before",
	"go/T409/behind a call that panics":              "after the switch: the full meaning of recovers",
	"py/T608/set where a type fixes the members":     "after the switch: the members that a type fixes",
	"go/T610/a call that may come":                   "after the switch: the expected calls of testify",
	"go/T610/an expected call that nothing verifies": "after the switch: the expected calls of testify",
	"go/T610/one argument of a call":                 "after the switch: the expected calls of testify",
	"go/T702/generated, verified by its maker":       "after the switch: the expected calls of generated doubles",
	"py/T702/check without what it compares with":    "after the switch: a check that lacks an argument",
	"py/T702/check of an awaited call":               "after the switch: the awaited calls of a double",
	"py/T610/any argument of an awaited call":        "after the switch: the awaited calls of a double",
}

// settle fails for a case that does not hold, except for one that waits and that
// the answer leaves open, and for one that holds and is still said to wait.
func settle(t *testing.T, id string, holds, open bool, message string) {
	t.Helper()
	switch why := waiting[id]; {
	case holds && why != "":
		t.Errorf("%s holds now, so remove what it waits for: %s", id, why)
	case !holds && (why == "" || !open):
		t.Error(message)
	}
}
