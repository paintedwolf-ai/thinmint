package engine

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRegistryFactClassification(t *testing.T) {
	reg := Registry()
	if err := ValidateRegistryClasses(reg); err != nil {
		t.Fatalf("live Registry failed classification check: %v", err)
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
	surfaces := graph.SurfacesWith(nil)
	if len(surfaces) == 0 {
		t.Fatal("expected non-empty surfaces")
	}
	seenKeys := map[string]bool{}
	for _, b := range narrowConstructBindings {
		if seenKeys[b.key] {
			t.Errorf("duplicate narrowConstructBindings key %q", b.key)
		}
		seenKeys[b.key] = true
		if b.key != "field:parameters" {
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
		if res, _ := graph.EvaluateConstructConformance(b.construct, nil); len(res) == 0 {
			t.Errorf("narrowConstructBindings key %q references unknown construct %q", b.key, b.construct)
		}
	}
}

func TestCallsResolvedNeedsEveryCallToBeVisible(t *testing.T) {
	known := func() *graph.Test {
		return &graph.Test{Lang: "py", Operations: []*graph.Operation{{Name: "compute", Production: true}}}
	}
	with := func(edit func(*graph.Test)) *graph.Test {
		v := known()
		edit(v)
		return v
	}
	extent := func(e graph.Extent) *graph.Test {
		return with(func(v *graph.Test) { v.Unknowns = []*graph.Unknown{{Extent: e}} })
	}
	for name, c := range map[string]struct {
		test *graph.Test
		want query.Truth
	}{
		"every call resolved":         {known(), query.True},
		"a captured variable changes": {extent(graph.VariableExtent), query.True},
		"an unresolved call":          {extent(graph.CallExtent), query.Unknown},
		"an opaque construct":         {extent(graph.ConstructExtent), query.Unknown},
		"an opaque declaration":       {extent(graph.DeclarationExtent), query.Unknown},
		"a partly resolved callee":    {with(func(v *graph.Test) { v.Operations[0].Unknown = true }), query.Unknown},
		"a call inside a resolved callee": {with(func(v *graph.Test) {
			v.Operations = append(v.Operations, &graph.Operation{Name: "inner", Unknown: true})
		}), query.Unknown},
	} {
		a := newArena()
		if got := a.fact("calls_resolved", []any{a.wrap(c.test)}); got != c.want {
			t.Errorf("%s: calls_resolved = %s, want %s", name, got, c.want)
		}
	}
}

func TestCallsResolvedReadsParsedCallees(t *testing.T) {
	const suite = `package shop

import "testing"

func TestRecorder(t *testing.T) {
	r := &Recorder{}
	r.Verify(t)
}
`
	for name, c := range map[string]struct {
		body string
		want query.Truth
	}{
		"callee resolved":          {"r.got = r.want", query.True},
		"callee reports a failure": {"if r.got != r.want {\n\t\tt.Errorf(\"got %d\", r.got)\n\t}", query.True},
		// The package diff is not part of the project.
		"callee partly resolved": {"diff.Report(t, r.got, r.want)", query.Unknown},
	} {
		i := index.New(nil, nil)
		for path, source := range map[string]string{
			"recorder.go":      "package shop\n\nimport (\n\t\"testing\"\n\n\t\"example.com/diff\"\n)\n\nvar _ = diff.Report\n\ntype Recorder struct{ want, got int }\n\nfunc (r *Recorder) Verify(t testing.TB) {\n\t" + c.body + "\n}\n",
			"recorder_test.go": suite,
		} {
			if err := i.Add(path, []byte(source)); err != nil {
				t.Fatal(err)
			}
		}
		tests := i.Open().Tests("recorder_test.go")
		if len(tests) != 1 {
			t.Fatalf("%s: %d declarations", name, len(tests))
		}
		a := newArena()
		if got := a.fact("calls_resolved", []any{a.wrap(tests[0])}); got != c.want {
			t.Errorf("%s: calls_resolved = %s, want %s", name, got, c.want)
		}
	}
}
