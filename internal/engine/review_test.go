package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"testing"
)

func TestReviewRespectsEvaluatedIdentity(t *testing.T) {
	a := newArena()
	x, y := &graph.Value{Kind: "call", Name: "read"}, &graph.Value{Kind: "call", Name: "read"}
	a.wrap(x)
	a.wrap(y)
	check := &graph.Check{Operands: []*graph.Value{x}}
	first := Finding{ID: "first", Binding: a.binding(check), Rule: query.Rule{ID: "Fragment", Risk: "missing item", Witness: "source_span"}}
	replay := first
	replay.ID = "replay"
	replay.Binding = a.binding(&constraintObservation{result: x})
	replay.Rule.ID = "Example"
	replay.Rule.Witness = "typed_value"
	independent := first
	independent.ID = "second"
	independent.Binding = a.binding(y)
	other := first
	other.ID = "third"
	other.Rule.Risk = "order"
	check.Controls = []*graph.Value{y}
	conditional := first
	conditional.ID = "guarded"
	conditional.Binding = a.binding(check)
	g := Group{Findings: []Finding{first, replay, independent, other, conditional}}
	rows := g.Reviews()
	if len(rows) != 4 || rows[0].ID != replay.ID || len(rows[0].Additional) != 1 || rows[0].Additional[0].ID != first.ID || g.Findings[0].ID != first.ID {
		t.Fatalf("lost distinct proof: %+v", rows)
	}
}

func TestSettledFactThreeValued(t *testing.T) {
	a := newArena()
	joined := &graph.Region{Kind: "detached", Settled: true}
	unsettled := &graph.Region{Kind: "detached", Settled: false}
	uncertain := &graph.Region{Kind: "detached", Settled: false, SettledUnknown: true}

	if got := a.fact("settled", []any{a.wrap(joined)}); got != query.True {
		t.Fatalf("settled(joined) = %v, want True", got)
	}
	if got := a.fact("settled", []any{a.wrap(unsettled)}); got != query.False {
		t.Fatalf("settled(unsettled) = %v, want False", got)
	}
	if got := a.fact("settled", []any{a.wrap(uncertain)}); got != query.Unknown {
		t.Fatalf("settled(uncertain) = %v, want Unknown", got)
	}

	plan, err := query.Compile([]query.Source{{
		Name: "settled_probe.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
- id: P_POS
  title: settled positive
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      exists:
        from: test.regions
        as: r
        where:
          fact: [settled, r]
  witness: source_span
  risk: probe
  advice: probe
- id: P_NEG
  title: settled negated
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      exists:
        from: test.regions
        as: r
        where:
          not:
            fact: [settled, r]
  witness: source_span
  risk: probe
  advice: probe
`),
	}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	evalOne := func(r *graph.Region) (pos, neg bool) {
		chk := &graph.Check{Kind: "truthy"}
		gt := &graph.Test{Checks: []*graph.Check{chk}, Regions: []*graph.Region{r}}
		ar := newArena()
		res := plan.Eval("test", map[string]any{"test": ar.wrap(gt)}, ar.fact)
		for _, m := range res.Matches {
			if m.Rule.ID == "P_POS" {
				pos = true
			}
			if m.Rule.ID == "P_NEG" {
				neg = true
			}
		}
		return pos, neg
	}
	if pos, neg := evalOne(joined); !pos || neg {
		t.Fatalf("joined: pos=%v neg=%v, want true/false", pos, neg)
	}
	if pos, neg := evalOne(unsettled); pos || !neg {
		t.Fatalf("unsettled: pos=%v neg=%v, want false/true", pos, neg)
	}
	if pos, neg := evalOne(uncertain); pos || neg {
		t.Fatalf("uncertain: pos=%v neg=%v, want false/false (abstain under both polarities)", pos, neg)
	}
}
