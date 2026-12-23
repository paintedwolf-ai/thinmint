package conformance_test

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// unsaid lists, for a surface, the words of the facts that lowering never says
// there, each with the reason.
var unsaid = map[string]map[string]string{}

// TestLoweringSaysEveryWord guards the closed lists that rules choose from. A
// rule that asks for a word that lowering never says would find nothing and say
// nothing. The examples of the rules and the pairs show what a finished surface
// must say.
func TestLoweringSaysEveryWord(t *testing.T) {
	surfaces := finished
	if only := os.Getenv("THINMINT_CORE_SURFACE"); only != "" {
		surfaces = map[string]bool{only: true}
	}
	sources := map[string][]map[string]string{}
	for _, r := range pairPlan(t).Rules {
		for _, ex := range r.Examples {
			sources[ex.Surface] = append(sources[ex.Surface], ex.Files)
		}
	}
	for _, o := range loadPairs(t) {
		for _, p := range o.Pairs {
			for _, c := range p.cases() {
				sources[p.Surface] = append(sources[p.Surface], c.files)
			}
		}
	}
	for surface := range surfaces {
		said := words{said: map[string]bool{}, seen: map[any]bool{}}
		for _, files := range sources[surface] {
			r, err := readCore(files)
			if err != nil {
				t.Fatal(err)
			}
			for _, tests := range r.tests {
				said.walk(reflect.ValueOf(tests))
			}
		}
		for _, word := range asked() {
			reason := unsaid[surface][word]
			if said.said[word] == (reason == "") {
				continue
			}
			if reason != "" {
				t.Errorf("%s: %s is said, and the list says %q", surface, word, reason)
			} else {
				t.Errorf("%s: no example says %s", surface, word)
			}
		}
	}
}

// asked lists the words that a rule can ask for. A shape is asked by the engine.
func asked() []string {
	var out []string
	for list, words := range engine.Registry().Choices {
		if slices.Contains([]string{"OperatorKind", "CheckVariant", "QuantifierKind", "RegionKind", "ExitKind", "FlowKind", "UnknownExtent"}, list) {
			for _, w := range words {
				out = append(out, list+" "+w)
			}
		}
	}
	for _, s := range []graph.ShapeKind{graph.SequenceLiteral, graph.MappingLiteral, graph.IndexAccess} {
		out = append(out, fmt.Sprint("ShapeKind ", s))
	}
	for _, s := range []graph.StdKind{graph.StdArray, graph.StdCollection, graph.StdText, graph.StdMapping} {
		out = append(out, fmt.Sprint("StdKind ", s))
	}
	slices.Sort(out)
	return out
}

// words collects the words that facts say.
type words struct {
	said map[string]bool
	seen map[any]bool
}

func (w words) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() || w.seen[v.Interface()] {
			return
		}
		w.seen[v.Interface()] = true
		w.note(v.Interface())
		w.walk(v.Elem())
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			w.walk(v.Index(i))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				w.walk(v.Field(i))
			}
		}
	}
}

func (w words) note(fact any) {
	switch f := fact.(type) {
	case *graph.Check:
		w.said["OperatorKind "+f.Kind], w.said["CheckVariant "+f.Variant] = true, true
	case *graph.Region:
		w.said["RegionKind "+f.Kind] = true
	case *graph.Exit:
		w.said["ExitKind "+f.Kind] = true
	case *graph.FlowEdge:
		w.said["FlowKind "+f.Kind] = true
	case *graph.Unknown:
		w.said["UnknownExtent "+map[graph.Extent]string{graph.CallExtent: "call", graph.VariableExtent: "variable", graph.ConstructExtent: "construct", graph.DeclarationExtent: "declaration"}[f.Extent]] = true
	case *graph.Value:
		if f.Kind == "quantifier" {
			w.said["QuantifierKind "+f.Name] = true
		}
		w.said[fmt.Sprint("ShapeKind ", f.ShapeKind)], w.said[fmt.Sprint("StdKind ", f.StdKind)] = true, true
	}
}
