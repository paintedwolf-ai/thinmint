package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"testing"
)

func TestRevisionQueriesUnderNegation(t *testing.T) {
	const source = `schema: thinmint.rules/v1
rules:
  - id: Rejects
    title: Rejects this value
    scope: change
    severity: low
    claim: cannot_fail
    select:
      from: before.checks
      as: item
      where:
        not:
          fact: [accepts_after, change, item.expected]
    witness: revision_pair
    risk: A former boundary fails.
    advice: Check the boundary.
  - id: NoAlternative
    title: No alternative
    scope: change
    severity: low
    claim: cannot_fail
    select:
      from: before.checks
      as: item
      where:
        all:
          - complete: before
          - complete: after
          - not:
              exists:
                from: change.values
                as: v
                where:
                  fact: [accepts_after, change, v]
    witness: revision_pair
    risk: No newly admitted value.
    advice: Check the boundary.
`
	plan, err := query.Compile([]query.Source{{Name: "revision.yaml", Data: []byte(source)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	test := func(use, comparison string) *graph.Test {
		idx := index.New(nil, nil)
		if err := idx.Add("score.py", []byte("def score(n):\n    return n+1\n")); err != nil {
			t.Fatal(err)
		}
		src := "from score import score\ndef test_value():\n    x = score(1)\n    _ = " + use + "\n    assert x " + comparison + " 0\n"
		if err := idx.Add("test_score.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		return idx.Open().Tests("test_score.py")[0]
	}
	for _, tc := range []struct {
		use, comparison string
		want            query.Truth
	}{
		{"4 / x", ">=", query.Unknown}, {"x / 2", ">=", query.False}, {"4 / x", ">", query.True},
	} {
		a := newArena()
		c, ok := a.delta(test(tc.use, ">"), test(tc.use, tc.comparison))
		if !ok || c == nil {
			t.Fatal("missing revision")
		}
		fields := a.revision(c)
		for _, rule := range []string{"Rejects", "NoAlternative"} {
			tr, err := plan.TraceRule(rule, "change", fields, a.fact)
			if err != nil {
				t.Fatal(err)
			}
			if len(tr.Bindings) != 1 || tr.Bindings[0].Truth != tc.want {
				t.Fatalf("%s %s %s: want %v, got %+v", rule, tc.use, tc.comparison, tc.want, tr.Bindings)
			}
		}
	}
}
