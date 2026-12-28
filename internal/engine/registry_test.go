package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func validateRegistryClasses(r query.Registry) error {
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(r.Facts)) {
		meta, ok := r.FactDocs[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("fact %q missing FactDocs entry", name))
			continue
		}
		switch meta.Class {
		case FactClassPrimitive, FactClassDerivable, FactClassReplay:
		default:
			problems = append(problems, fmt.Sprintf("fact %q has invalid or empty class %q", name, meta.Class))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(r.FactDocs)) {
		if _, ok := r.Facts[name]; !ok {
			problems = append(problems, fmt.Sprintf("FactDocs entry %q is not registered in Facts", name))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("registry fact classification invalid: %s", strings.Join(problems, "; "))
	}
	return nil
}

func TestRegistryFactClassification(t *testing.T) {
	reg := Registry()
	if err := validateRegistryClasses(reg); err != nil {
		t.Fatalf("live Registry failed classification check: %v", err)
	}

	checks := map[string]string{
		"check_operator":      FactClassPrimitive,
		"guard_conflict":      FactClassReplay,
		"accepts_before":      FactClassReplay,
		"accepts_after":       FactClassReplay,
		"consistent":          FactClassReplay,
		"flows_to":            FactClassPrimitive,
		"unknown_extent":      FactClassPrimitive,
		"unknown_reaches":     FactClassPrimitive,
		"unknown_hides_check": FactClassPrimitive,
	}
	for name, want := range checks {
		got := reg.FactDocs[name].Class
		if got != want {
			t.Errorf("fact %q class = %q, want %q", name, got, want)
		}
	}
}

func TestRegistryRejectsInvalidFactClasses(t *testing.T) {
	for name, breakRegistry := range map[string]func(query.Registry){
		"empty class":       func(r query.Registry) { r.FactDocs["subject"] = query.FactMeta{} },
		"unknown class":     func(r query.Registry) { r.FactDocs["subject"] = query.FactMeta{Class: "other"} },
		"missing metadata":  func(r query.Registry) { delete(r.FactDocs, "subject") },
		"unregistered fact": func(r query.Registry) { delete(r.Facts, "subject") },
	} {
		reg := query.Registry{
			Facts:    map[string][]string{"known": {"Value"}, "subject": {"Check"}},
			FactDocs: map[string]query.FactMeta{"known": {Class: FactClassPrimitive}, "subject": {Class: FactClassReplay}},
		}
		breakRegistry(reg)
		if err := validateRegistryClasses(reg); err == nil || !strings.Contains(err.Error(), "subject") {
			t.Errorf("%s: expected a classification error for subject, got %v", name, err)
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
		tests, readErr := i.Open().Tests("recorder_test.go", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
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
			for field := range n.Gaps {
				if _, ok := fields[field]; !ok {
					t.Errorf("undeclared uncertainty on %s.%s", kind, field)
				}
			}
			for field, typ := range fields {
				if strings.HasPrefix(typ, "[]") && n.Incomplete(field) != hidden {
					t.Errorf("%s.%s incomplete = %t, want %t", kind, field, n.Incomplete(field), hidden)
				}
			}
		}
	}
}

func TestRegistryWitnessSubjects(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- {id: Selected, title: Selected item, scope: %s, severity: low, claim: cannot_fail,
   select: {from: %s, as: item, where: {compare: [eq, 1, 1]}},
   witness: %s, risk: Unchecked result, advice: Review the selected item.}
`
	reg := Registry()
	// Only the outer selection supplies the witness. Each selectable kind
	// has a collection directly on a scope root.
	type selector struct{ scope, path string }
	paths := map[string][]selector{}
	for scope, roots := range reg.Scopes {
		for root, typ := range roots {
			for field, result := range reg.Fields[typ] {
				paths[result] = append(paths[result], selector{scope, root + "." + field})
			}
		}
	}
	for witness, kinds := range reg.Witnesses {
		for _, kind := range kinds {
			selectors := paths["[]"+kind]
			if len(selectors) == 0 {
				t.Errorf("%s advertises %s without a selectable collection", witness, kind)
			}
			for _, sel := range selectors {
				source := fmt.Sprintf(rule, sel.scope, sel.path, witness)
				if _, err := query.Compile([]query.Source{{Name: "select.yaml", Data: []byte(source)}}, reg); err != nil {
					t.Errorf("%s on %s: %v", witness, sel.path, err)
				}
			}
		}
	}
}
