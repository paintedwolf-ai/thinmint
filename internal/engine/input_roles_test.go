package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSuppliedArguments(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want query.Truth
	}{
		{"f(x=1)==f(x=1)", query.True},
		{"f(x=1)==f(x=2)", query.False},
		{"f(x=1)==f(y=1)", query.Unknown},
		{"f(x=1,y=2)==f(y=2,x=1)", query.Unknown},
		{"f(1)==f(1,0)", query.Unknown},
		{"f(1)==f(x=1)", query.Unknown},
		{"f(*'ab')==f('ab')", query.Unknown},
		{"f(*'ab')==f(*'ab')", query.Unknown},
	} {
		idx := index.New(nil, nil)
		src := "def f(x=0,y=0): return x+y\ndef test_args(): assert " + tc.expr + "\n"
		if err := idx.Add("test_args.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		lowered, readErr := idx.Open().Tests("test_args.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		ops := lowered[0].Operations
		if len(ops) != 2 {
			t.Fatalf("%s: %d operations", tc.expr, len(ops))
		}
		a := newArena()
		if got := a.fact("same_inputs", []any{a.wrap(ops[0]), a.wrap(ops[1])}); got != tc.want {
			t.Errorf("%s: same_inputs is %v, want %v", tc.expr, got, tc.want)
		}
	}
}
