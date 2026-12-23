package conformance_test

import (
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// without lists, for a surface, the facts that its language cannot have, with
// the reason.
var without = map[string]map[string]string{}

// TestLoweringGivesEveryFact guards the readers of facts. One that lowering
// never sets reads as a no, so a rule that needs it would find nothing and say
// nothing. The examples of the rules show what a finished surface must give. Set
// THINMINT_CORE_SURFACE to see one that is not finished.
func TestLoweringGivesEveryFact(t *testing.T) {
	surfaces := finished
	if only := os.Getenv("THINMINT_CORE_SURFACE"); only != "" {
		surfaces = map[string]bool{only: true}
	}
	bySurface := map[string]*given{}
	for _, r := range pairPlan(t).Rules {
		for _, ex := range r.Examples {
			if !surfaces[ex.Surface] {
				continue
			}
			if bySurface[ex.Surface] == nil {
				bySurface[ex.Surface] = &given{fields: map[string]bool{}, seen: map[any]bool{}}
			}
			bySurface[ex.Surface].example(t, ex)
		}
	}
	for surface := range surfaces {
		g := bySurface[surface]
		if g == nil {
			t.Errorf("%s has no example", surface)
			continue
		}
		var names []string
		for name := range g.fields {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			set, reason := g.fields[name], without[surface][name]
			switch {
			case set && !graph.Given(name):
				t.Errorf("%s: %s is given, so its readers need no unknown", surface, name)
			case set && reason != "":
				t.Errorf("%s: %s is given, and the list says %q", surface, name, reason)
			case !set && reason == "" && graph.Given(name):
				t.Errorf("%s: no example gives %s", surface, name)
			}
		}
	}
}

// given collects the exported fields of the facts, and whether one was set.
type given struct {
	fields map[string]bool
	seen   map[any]bool
}

func (g *given) example(t *testing.T, ex query.Example) {
	x := index.New(nil, nil)
	for path, text := range ex.Files {
		if err := x.Add(query.NormalizeExamplePath(path), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	open := x.Open()
	for path := range ex.Files {
		for _, test := range open.Tests(query.NormalizeExamplePath(path)) {
			g.walk(reflect.ValueOf(test))
		}
	}
}

func (g *given) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() || g.seen[v.Interface()] {
			return
		}
		g.seen[v.Interface()] = true
		g.walk(v.Elem())
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			g.walk(v.Index(i))
		}
	case reflect.Map:
		for i := v.MapRange(); i.Next(); {
			g.walk(i.Key())
			g.walk(i.Value())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			if !f.Anonymous {
				name := v.Type().Name() + "." + f.Name
				g.fields[name] = g.fields[name] || !v.Field(i).IsZero()
			}
			g.walk(v.Field(i))
		}
	}
}
