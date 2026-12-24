package engine

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestFileConstantUnderNegation(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
  - id: NoConstant
    title: No common answer
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.subjects
      as: item
      where:
        not:
          fact: [file_constant, test, item]
    witness: source_span
    risk: No constant fits.
    advice: Check individual results.
`
	plan, err := query.Compile([]query.Source{{Name: "rule.yaml", Data: []byte(rule)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, peer string
		checks     int
		want       query.Truth
	}{
		{"replayable", "assert x >= 0", 1, query.False},
		{"conditional", "if x is not None:\n        assert x > 0", 1, query.Unknown},
		{"membership", "assert x in [3, 4]", 1, query.Unknown},
		{"budget", strings.Repeat("assert x >= 0\n    ", 256), 256, query.Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := index.New(nil, nil)
			if err := idx.Add("prod.py", []byte("def score(n):\n    return n\n")); err != nil {
				t.Fatal(err)
			}
			src := "from prod import score\n\ndef test_local():\n    assert score(3) >= 0\n\ndef test_peer():\n    x=score(4)\n    " + tc.peer + "\n"
			if err := idx.Add("test_score.py", []byte(src)); err != nil {
				t.Fatal(err)
			}
			tests := idx.Open().Tests("test_score.py")
			if len(tests) != 2 || tests[0].Name != "test_local" || len(tests[1].Checks) != tc.checks {
				t.Fatal("missing checks")
			}
			a := newArena()
			a.domains = fileDomains(tests)
			tr, err := plan.TraceRule("NoConstant", "test", fields{"test": a.wrap(tests[0])}, a.fact)
			if err != nil {
				t.Fatal(err)
			}
			if len(tr.Bindings) != 1 || tr.Bindings[0].Truth != tc.want {
				t.Fatalf("want %s, got %+v", tc.want, tr.Bindings)
			}
		})
	}
}
