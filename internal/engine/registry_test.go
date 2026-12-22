package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRegistryFactClassification(t *testing.T) {
	reg := Registry()
	if err := ValidateRegistryClasses(reg); err != nil {
		t.Fatalf("live Registry failed classification check: %v", err)
	}
	if len(reg.Facts) < 100 {
		t.Fatalf("expected full fact registry, got %d facts", len(reg.Facts))
	}

	// Positive cases required by FM01/FM07.
	checks := map[string]string{
		"check_operator":  FactClassPrimitive,
		"complementary":   FactClassDerivable,
		"accepts_family":  FactClassReplay,
		"accepts_before":  FactClassReplay,
		"accepts_after":   FactClassReplay,
		"consistent":      FactClassReplay,
		"flows_to":        FactClassPrimitive,
		"flow_kind":       FactClassPrimitive,
		"unknown_extent":  FactClassPrimitive,
		"unknown_reaches": FactClassPrimitive,
		"testing_handle":  FactClassPrimitive,
	}
	for name, want := range checks {
		got := reg.FactDocs[name].Class
		if got != want {
			t.Errorf("fact %q class = %q, want %q", name, got, want)
		}
	}
}

func TestValidateRegistryClassesRejectsUnclassified(t *testing.T) {
	reg := query.Registry{
		Facts: map[string][]string{
			"known_prim":   {"Value"},
			"unclassified": {"Check"},
		},
		FactDocs: map[string]query.FactMeta{
			"known_prim":   {Class: FactClassPrimitive},
			"unclassified": {Question: "missing class"},
		},
	}
	err := ValidateRegistryClasses(reg)
	if err == nil {
		t.Fatal("expected ValidateRegistryClasses to reject unclassified fact")
	}
	if !strings.Contains(err.Error(), "unclassified") {
		t.Fatalf("expected error to name unclassified fact, got %v", err)
	}

	// Also reject a fact completely missing from FactDocs.
	reg2 := query.Registry{
		Facts: map[string][]string{
			"orphan_fact": {"Test"},
		},
		FactDocs: map[string]query.FactMeta{},
	}
	if err := ValidateRegistryClasses(reg2); err == nil || !strings.Contains(err.Error(), "orphan_fact") {
		t.Fatalf("expected error naming orphan_fact, got %v", err)
	}
}

func TestDoubleDerivedUnresolvedOriginPolarity(t *testing.T) {
	const rulesYAML = `schema: thinmint.rules/v1
rules:
- id: P_DD_POS
  title: Positive double_derived
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [double_derived, c.subject]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
- id: P_DD_NEG
  title: Negated double_derived
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [double_derived, c.subject]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
`
	plan, err := query.Compile([]query.Source{{Name: "dd_probe.yaml", Data: []byte(rulesYAML)}}, Registry())
	if err != nil {
		t.Fatalf("compile probe: %v", err)
	}
	cfgOp := &graph.Operation{Name: "cfg", MockSetup: true}
	cases := []struct {
		name    string
		origin  *graph.Operation
		posWant query.Truth
		negWant query.Truth
	}{
		{"missing_origin_attr", nil, query.True, query.False},
		{"configured_origin", &graph.Operation{Name: "m", Configuration: cfgOp}, query.False, query.True},
		{"unresolved_origin", &graph.Operation{Name: "m", Unknown: true}, query.Unknown, query.Unknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			subj := &graph.Value{Kind: "call", Name: "m", Double: true, DoubleAutoMembers: true, Origin: tc.origin}
			chk := &graph.Check{Kind: "equal", Operands: []*graph.Value{subj, {Kind: "number", Raw: "1"}}}
			tst := &graph.Test{Name: tc.name, Checks: []*graph.Check{chk}}
			a := newArena()
			root := a.wrap(tst)
			for _, pair := range []struct {
				id   string
				want query.Truth
			}{
				{"P_DD_POS", tc.posWant},
				{"P_DD_NEG", tc.negWant},
			} {
				tr, err := plan.TraceRule(pair.id, "test", fields{"test": root}, a.fact)
				if err != nil {
					t.Fatalf("TraceRule(%s): %v", pair.id, err)
				}
				if len(tr.Bindings) != 1 || tr.Bindings[0].Truth != pair.want {
					t.Errorf("%s (%s): want 1 binding with truth %s, got %+v", pair.id, tc.name, pair.want, tr.Bindings)
				}
			}
		})
	}
}

func TestNarrowConstructBindingsMatchRegisteredFacts(t *testing.T) {
	reg := Registry()
	conventions := frameworks.Builtin()
	surfaces := graph.SurfacesWith(conventions)
	if len(surfaces) == 0 {
		t.Fatal("expected non-empty surfaces")
	}
	predEntries, err := os.ReadDir(filepath.Join("..", "..", "predicates"))
	if err != nil {
		t.Fatalf("read bundled predicates: %v", err)
	}
	var predSources []query.Source
	for _, entry := range predEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		data, err := os.ReadFile(filepath.Join("..", "..", "predicates", entry.Name()))
		if err != nil {
			t.Fatalf("read predicate %s: %v", entry.Name(), err)
		}
		predSources = append(predSources, query.Source{Name: entry.Name(), Data: data})
	}
	plan, err := query.Compile(predSources, reg)
	if err != nil {
		t.Fatalf("compile bundled predicates: %v", err)
	}
	seenKeys := map[string]bool{}
	for _, b := range narrowConstructBindings {
		if seenKeys[b.key] {
			t.Errorf("duplicate narrowConstructBindings key %q", b.key)
		}
		seenKeys[b.key] = true
		if pred, isCall := strings.CutPrefix(b.key, "call:"); isCall {
			if _, err := plan.Describe("predicates", pred); err != nil {
				t.Errorf("narrowConstructBindings key %q references unknown predicate %q: %v", b.key, pred, err)
			}
		} else if b.key != "field:parameters" {
			base, _, _ := strings.Cut(b.key, ":")
			if _, ok := reg.Facts[base]; !ok {
				t.Errorf("narrowConstructBindings key %q references unregistered fact %q", b.key, base)
			}
			if _, ok := reg.FactDocs[base]; !ok {
				t.Errorf("narrowConstructBindings key %q references undocumented fact %q", b.key, base)
			}
		}
		if _, ok := surfaces[0].Capabilities[b.parentCap]; !ok {
			t.Errorf("narrowConstructBindings key %q references unknown parent capability %q", b.key, b.parentCap)
		}
		if res, _ := graph.EvaluateConstructConformance(b.construct, conventions); len(res) == 0 {
			t.Errorf("narrowConstructBindings key %q references unknown construct %q", b.key, b.construct)
		}
	}
}
