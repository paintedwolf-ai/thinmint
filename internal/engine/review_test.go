package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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

func TestRegionKindThreeValuedNegation(t *testing.T) {
	a := newArena()
	branch := &graph.Region{Kind: "branch"}
	body := &graph.Region{Kind: "body"}
	uncertain := &graph.Region{Kind: "body", MayBe: "branch"}

	if got := a.fact("region_kind", []any{a.wrap(branch), "branch"}); got != query.True {
		t.Fatalf("region_kind(branch, branch) = %v, want True", got)
	}
	if got := a.fact("region_kind", []any{a.wrap(body), "branch"}); got != query.False {
		t.Fatalf("region_kind(body, branch) = %v, want False", got)
	}
	if got := a.fact("region_kind", []any{a.wrap(uncertain), "branch"}); got != query.Unknown {
		t.Fatalf("region_kind(uncertain, branch) = %v, want Unknown", got)
	}

	plan, err := query.Compile([]query.Source{{
		Name: "region_kind_probe.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
- id: P_POS
  title: region_kind positive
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
          fact: [region_kind, r, branch]
  witness: source_span
  risk: probe
  advice: probe
- id: P_NEG
  title: region_kind negated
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
            fact: [region_kind, r, branch]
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
	if pos, neg := evalOne(branch); !pos || neg {
		t.Fatalf("branch: pos=%v neg=%v, want true/false", pos, neg)
	}
	if pos, neg := evalOne(body); pos || !neg {
		t.Fatalf("body: pos=%v neg=%v, want false/true", pos, neg)
	}
	if pos, neg := evalOne(uncertain); pos || neg {
		t.Fatalf("uncertain: pos=%v neg=%v, want false/false (abstain under both polarities)", pos, neg)
	}
}

func TestUnnamedInspectionLabels(t *testing.T) {
	first, second := &graph.Test{}, &graph.Test{}
	tests := []*graph.Test{first, second}
	for label, want := range map[string]*graph.Test{"anonymous": first, "anonymous #2": second} {
		if got, err := findTestByName(tests, label); err != nil || got != want {
			t.Fatalf("%q: got %p, want %p, error %v", label, got, want, err)
		}
	}
	// Distinct containers restart numbering in the scanner.
	second.Container = []string{"other"}
	if got, err := findTestByName(tests, "anonymous"); err == nil || got != nil {
		t.Fatal("selected one of two indistinguishable labels")
	}
	if got, err := findTestByName(tests, "anonymous #2"); err != nil || got != nil {
		t.Fatal("invented a cross-container ordinal")
	}
}
