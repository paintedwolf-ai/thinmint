package engine

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestHelperOperations(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- id: NoProduction
  title: No production calls
  scope: test
  about: checks
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [calls_resolved, test]
      - none: {from: test.operations, as: op, where: {fact: [production, op]}}
  witness: source_span
  risk: The test never calls production code.
  advice: Check the implementation.
`
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, call, py, goBody string
		want                   query.Truth
	}{
		{"direct", "bump(4)", "return n", "return n", query.False},
		{"arithmetic", "lift(4)", "return n+1", "return n+1", query.True},
		{"returned", "lift(4)", "return bump(n)", "return bump(n)", query.Unknown},
		{"discarded", "lift(4)", "bump(n); return n+1", "bump(n); return n+1", query.Unknown},
		{"followed", "lift(4)", "assert n; return bump(n)", "if n<0 {panic(n)}; return bump(n)", query.False},
	} {
		for path, files := range map[string]map[string]string{
			"test_math.py": {
				"maths.py":     "def bump(n): return n+1\n",
				"test_math.py": fmt.Sprintf("from maths import bump\ndef lift(n): %s\ndef test_lift(): assert %s == 5\n", tc.py, tc.call),
			},
			"math_test.go": {
				"math.go":      "package maths\nfunc bump(n int)int{return n+1}\n",
				"math_test.go": fmt.Sprintf("package maths\nimport \"testing\"\nfunc lift(n int)int{%s}\nfunc TestLift(t *testing.T){if %s!=5 {t.Fatal()}}\n", tc.goBody, tc.call),
			},
		} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				i := index.New(nil, nil)
				for file, src := range files {
					if err := i.Add(file, []byte(src)); err != nil {
						t.Fatal(err)
					}
				}
				tests := i.Open().Tests(path)
				if len(tests) != 1 {
					t.Fatalf("got %d tests", len(tests))
				}
				g := tests[0]
				a := newArena()
				root := a.wrap(g)
				trace, err := plan.TraceRule("NoProduction", "test", fields{"test": root}, a.fact)
				if err != nil || len(trace.Bindings) == 0 || trace.Bindings[0].Truth != tc.want || trace.BudgetExhausted {
					t.Fatalf("want %s, got %+v (%v)", tc.want, trace, err)
				}
				partial := tc.want == query.Unknown
				if root.Incomplete["arguments"] != partial || root.Incomplete["results"] != partial || len(g.Paths) == 0 || a.wrap(g.Paths[0]).Incomplete["operations"] != partial {
					t.Fatalf("test %v paths %v", root.Incomplete, g.Paths)
				}
				if len(g.Regions) == 0 || g.Regions[0].Kind != "body" || a.wrap(g.Regions[0]).Incomplete["operations"] {
					t.Fatal("lost the body region's own calls")
				}
			})
		}
	}
}
