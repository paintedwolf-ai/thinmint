package engine

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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
	read := func(checks string) *graph.Test {
		idx := index.New(nil, nil)
		if err := idx.Add("score.py", []byte("def score(n):\n    return n+1\n")); err != nil {
			t.Fatal(err)
		}
		src := "from score import score\ndef test_value():\n    x = score(1)\n" + checks
		if err := idx.Add("test_score.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		return idx.Open().Tests("test_score.py")[0]
	}
	test := func(use, comparison string) *graph.Test {
		return read("    _ = " + use + "\n    assert x " + comparison + " 0\n")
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

	for _, tc := range []struct {
		name, before, after string
		want                query.Truth
	}{
		{"independent", "    assert score(2) == 3\n    assert x == 2\n", "    assert score(2) == 3\n    assert x > 0\n", query.Unknown},
		{"unsupported", "    assert x == 2\n", "    assert isinstance(x, int)\n", query.Unknown},
		{"bounded", strings.Repeat("    assert x >= 0\n", 50) + "    assert x == 2\n", "    assert x >= 0\n", query.Unknown},
		{"incomparable", "    assert x == 2\n", "    assert x == 3\n", query.True},
		{"equivalent", "    assert x >= 1\n", "    assert x > 0\n", query.True},
		{"weaker", "    assert x == 2\n", "    assert x > 0\n", query.False},
	} {
		a := newArena()
		c, ok := a.delta(read(tc.before), read(tc.after))
		if !ok || c == nil || len(c.removed) == 0 {
			t.Fatalf("%s lost the removed check", tc.name)
		}
		tr, err := plan.TraceRule("NoAlternative", "change", a.revision(c), a.fact)
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.Bindings) == 0 || tr.Bindings[0].Truth != tc.want {
			t.Errorf("%s: want %v, got %+v", tc.name, tc.want, tr.Bindings)
		}
	}
}
