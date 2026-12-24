package engine

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestCaughtChecksUnderNegation(t *testing.T) {
	const source = `schema: thinmint.rules/v1
rules:
- id: NO_CATCH
  title: Check without an intercepted exit
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      not: {fact: [contains, test.caught_checks, item]}
  witness: source_span
  risk: Probe.
  advice: None.
`
	p, err := query.Compile([]query.Source{{Name: "negative.yaml", Data: []byte(source)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	c := &graph.Check{Kind: "truthy"}
	caught := &graph.Path{Checks: []*graph.Check{c}, Exits: []*graph.Exit{{Kind: "throw", Caught: true, Check: c}}}
	open := &graph.Path{Unknown: true}
	for _, tc := range []struct {
		name       string
		paths      []*graph.Path
		cut        bool
		matches    int
		incomplete bool
	}{
		{"no intercepted exit", []*graph.Path{{Checks: []*graph.Check{c}}}, false, 1, false},
		{"known interception", []*graph.Path{caught}, false, 0, false},
		{"missing path", []*graph.Path{open}, false, 0, true},
		{"merged catches", []*graph.Path{{MayCatch: true}}, false, 0, true},
		{"known despite open sibling", []*graph.Path{open, caught}, false, 0, false},
		{"declaration incomplete", nil, true, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			test := &graph.Test{Checks: []*graph.Check{c}, Paths: tc.paths}
			if tc.cut {
				test.Unresolvable("incomplete declaration")
			}
			a := newArena()
			got := p.Eval("test", fields{"test": a.wrap(test)}, a.fact)
			gap := query.Gap{Rule: "NO_CATCH", Name: "contains"}
			if len(got.Matches) != tc.matches || slices.Contains(got.Open, gap) != tc.incomplete || (got.Unknown > 0) != tc.incomplete {
				t.Fatalf("matches=%d unknown=%d gaps=%v", len(got.Matches), got.Unknown, got.Open)
			}
		})
	}
}
