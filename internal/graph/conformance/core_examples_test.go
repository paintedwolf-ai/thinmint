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
	ex.Waits = "" // it would excuse the answer, and this asks what it is
	rule.Examples = []query.Example{ex}
	rule.Unsupported = nil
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
	case len(rep.Failures) == 0 && rep.Passed == 1:
		return ex.Expect, ""
	case len(rep.Failures) == 0:
		return "not counted", "the example neither failed nor passed"
	}
	return rep.Failures[0].Got, rep.Failures[0].Detail + " [" + last.reasons() + "]"
}

// TestExamplesThroughCommonTree runs the examples of every rule through the
// common tree. All of them must hold on a finished surface. Set
// THINMINT_CORE_SURFACE to list what does not hold on another one.
func TestExamplesThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	only := os.Getenv("THINMINT_CORE_SURFACE")
	type sum struct {
		tally
		matches, found int
	}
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
			n := totals[key]
			got, detail := exemplified(plan, rule, ex)
			kind := n.count(got, []string{ex.Expect}, detail == "" && got == ex.Expect, ex.Waits)
			if ex.Expect == "match" {
				n.matches++
				if kind == "waits" || got == "match" || got == "evidence_mismatch" {
					n.found++
				}
			}
			if kind == "holds" || kind == "waits" {
				continue
			}
			lines = append(lines, fmt.Sprintf("%s %s %s: got %s, want %s; %s", kind, key, ex.Name, got, ex.Expect, detail))
			if finished[ex.Surface] {
				t.Error(lines[len(lines)-1])
			}
		}
	}
	all := tally{}
	for _, key := range slices.Sorted(maps.Keys(totals)) {
		n := totals[key]
		all = tally{holds: all.holds + n.holds, open: all.open + n.open, waits: all.waits + n.waits, unknown: all.unknown + n.unknown, wrong: all.wrong + n.wrong}
		switch surface, _, _ := strings.Cut(key, " "); {
		case n.matches == 0:
			t.Logf("%s: no example expects a match", key)
		case n.found == 0 && finished[surface]:
			t.Errorf("%s: no example matches, so its controls show nothing", key)
		}
		if n.waits+n.unknown+n.wrong > 0 {
			t.Logf("%s: %s", key, &n.tally)
		}
	}
	slices.Sort(lines)
	t.Logf("%s examples: %s\n%s", only, &all, strings.Join(lines, "\n"))
}

// waiting lists what the common tree leaves open until after the switch, with the
// reason. It excuses no wrong answer, and it ends when the answer holds.
var waiting = map[string]string{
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

// settle counts a case, and fails for one that does not hold, except where it
// waits and the answer leaves it open. One that holds must not wait.
func settle(t *testing.T, n *tally, id, got string, wants []string, holds bool, message string) {
	t.Helper()
	switch n.count(got, wants, holds, waiting[id]) {
	case "holds", "waits":
	default:
		if holds {
			message = "holds now, so remove what it waits for: " + waiting[id]
		}
		t.Errorf("%s: %s", id, message)
	}
}
