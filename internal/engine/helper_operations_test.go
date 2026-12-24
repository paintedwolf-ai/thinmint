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
	verify := func(t *testing.T, path string, files map[string]string, want query.Truth) {
		t.Helper()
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
		if err != nil || len(trace.Bindings) == 0 || trace.Bindings[0].Truth != want || trace.BudgetExhausted {
			t.Fatalf("want %s, got %+v (%v)", want, trace, err)
		}
		partial := want == query.Unknown
		if root.Incomplete["arguments"] != partial || root.Incomplete["results"] != partial || len(g.Paths) == 0 || a.wrap(g.Paths[0]).Incomplete["operations"] != partial {
			t.Fatalf("test %v paths %v", root.Incomplete, g.Paths)
		}
		if len(g.Regions) == 0 || g.Regions[0].Kind != "body" || a.wrap(g.Regions[0]).Incomplete["operations"] {
			t.Fatal("lost the body region's own calls")
		}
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
				verify(t, path, files, tc.want)
			})
		}
	}
	for _, tc := range []struct {
		name, helper, body string
		want               query.Truth
	}{
		{"production generator", "from maths import items", "for x in items(4): assert x==5", query.Unknown},
		{"delegating generator", "def items(n): yield bump(n)", "for x in items(4): assert x==5", query.Unknown},
		{"aliased generator", "def items(n): yield bump(n)", "src=items(4)\n    for x in src: assert x==5", query.Unknown},
		{"arithmetic generator", "def items(n): yield n+1", "for x in items(4): assert x==5", query.True},
		{"unconsumed", "def items(n): yield bump(n)", "src=items(4)\n    assert True", query.True},
		{"discarded generator", "def items(n): yield bump(n)", "items(4)\n    assert True", query.True},
		{"dead iteration", "def items(n): yield bump(n)", "src=items(4)\n    if False:\n        for x in src: pass\n    assert True", query.True},
		{"dead helper", "def lift(n): return bump(n)", "if False: lift(4)\n    assert True", query.True},
		{"after return", "def lift(n): return bump(n)", "assert True\n    return\n    lift(4)", query.True},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verify(t, "test_math.py", map[string]string{
				"maths.py":     "def bump(n): return n+1\ndef items(n): yield n+1\n",
				"test_math.py": "from maths import bump\n" + tc.helper + "\ndef test_lift():\n    " + tc.body + "\n",
			}, tc.want)
		})
	}
}
