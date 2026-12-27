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
		"guard_conflict":  FactClassReplay,
		"accepts_before":  FactClassReplay,
		"accepts_after":   FactClassReplay,
		"consistent":      FactClassReplay,
		"flows_to":        FactClassPrimitive,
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

func TestEnclosingUncertaintyUsesDeclaredFields(t *testing.T) {
	reg := Registry()
	for _, hidden := range []bool{false, true} {
		region, loop := &graph.Region{Kind: "body"}, &graph.Loop{Closed: true}
		test := &graph.Test{Regions: []*graph.Region{region}, Loops: []*graph.Loop{loop}}
		if hidden {
			test.Unknowns = []*graph.Unknown{{Extent: graph.ConstructExtent}}
		}
		a := newArena()
		a.wrap(test)
		for kind, n := range map[string]*node{"Region": a.wrap(region), "Loop": a.wrap(loop)} {
			fields, ok := reg.Fields[kind]
			if !ok {
				t.Fatalf("missing registry type %s", kind)
			}
			for field := range n.Incomplete {
				if _, ok := fields[field]; !ok {
					t.Errorf("undeclared uncertainty on %s.%s", kind, field)
				}
			}
			for field, typ := range fields {
				if strings.HasPrefix(typ, "[]") && n.Incomplete[field] != hidden {
					t.Errorf("%s.%s incomplete = %t, want %t", kind, field, n.Incomplete[field], hidden)
				}
			}
		}
	}
}
