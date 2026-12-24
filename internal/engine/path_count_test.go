package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestCheckedPathCount(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- id: SinglePath
  title: At most one checked path
  scope: test
  about: checks
  severity: low
  claim: cannot_fail
  witness: source_span
  risk: Other routes may be unchecked.
  advice: Inspect the other routes.
  select:
    from: test.checks
    as: item
    where:
      not:
        compare:
        - gt
        - count:
            from: test.paths
            as: route
            where:
              exists: {from: route.checks, as: c, where: {fact: [modeled_check, c]}}
        - 1
`
	plan, err := query.Compile([]query.Source{{Name: "count.yaml", Data: []byte(rule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	var pyBranches, goBranches strings.Builder
	for i := range 12 {
		fmt.Fprintf(&goBranches, "if flags[%d] { if false { t.Fatal() } }\n", i)
		fmt.Fprintf(&pyBranches, "    if flags[%d]: assert True\n", i)
	}
	for _, tc := range []struct {
		name, py, goBody string
		want             query.Truth
	}{
		{"one", "    pass\n", "", query.True},
		{"opaque call", "    verify()\n", "verify()", query.True},
		{"two", "    if flags[0]: return\n", "if flags[0] { return }", query.False},
		{"merged", "    if flags[0]: x = 2\n", "if flags[0] { x:=2; _=x }", query.Unknown},
		{"collapsed", pyBranches.String(), goBranches.String(), query.Unknown},
	} {
		for path, src := range map[string]string{
			"test_count.py": "from vendor import flags, verify\ndef test_count():\n    assert True\n" + tc.py + "    assert True\n",
			"count_test.go": "package count\nimport \"testing\"\nvar flags [12]bool\nfunc TestCount(t *testing.T) {\nif false { t.Fatal() }\n" + tc.goBody + "\nif 1 != 1 { t.Fatal() }\n}",
		} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				a, test := traceTest(t, path, src)
				trace, err := plan.TraceRule("SinglePath", "test", fields{"test": a.wrap(test)}, a.fact)
				if err != nil || trace.BudgetExhausted || len(trace.Bindings) == 0 || trace.Bindings[0].Truth != tc.want {
					t.Fatalf("want %s with %d paths and gaps %v, got %+v (%v)", tc.want, len(test.Paths), test.Reasons, trace, err)
				}
			})
		}
	}
}
