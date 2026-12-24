package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// The same binding can have one spelling or several. Its identity alone
// does not establish which name was written at either operand.
func TestSameSpelling(t *testing.T) {
	v := &graph.Value{Kind: "number", Raw: "4"}
	for _, tc := range []struct {
		written []string
		want    query.Truth
	}{
		{[]string{"a", "a"}, query.True},
		{[]string{"a", "b"}, query.False},
		{[]string{"a", ""}, query.Unknown},
		{nil, query.Unknown},
	} {
		c := &graph.Check{Kind: "equal", Operands: []*graph.Value{v, v}, Original: tc.written}
		a := newArena()
		if got := a.fact("same_spelling", []any{a.wrap(c)}); got != tc.want {
			t.Errorf("spellings %q: got %v, want %v", tc.written, got, tc.want)
		}
	}
}
