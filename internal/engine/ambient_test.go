package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestAmbientFollowsWhatAValueIsComputedFrom(t *testing.T) {
	variable := &graph.Value{Kind: "call", Ambient: true}
	text := &graph.Value{Kind: "text", Raw: `""`}
	unseen := &graph.Value{Kind: "call", Origin: &graph.Operation{Unknown: true}}
	compared := func(with ...*graph.Value) *graph.Value {
		return &graph.Value{Kind: "expression", Name: "!=", Deps: append(with, text)}
	}
	for name, c := range map[string]struct {
		value *graph.Value
		want  query.Truth
	}{
		"the variable":              {variable, query.True},
		"a comparison with it":      {compared(variable), query.True},
		"a comparison of that":      {compared(compared(variable)), query.True},
		"a comparison of a literal": {compared(text), query.False},
		"an unknown call":           {compared(unseen), query.Unknown},
		"both":                      {compared(unseen, variable), query.True},
		"production code given it":  {&graph.Value{Kind: "call", Origin: &graph.Operation{Production: true}, Args: []*graph.Value{variable}}, query.False},
	} {
		if got := newArena().fact("ambient", []any{newArena().wrap(c.value)}); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}
