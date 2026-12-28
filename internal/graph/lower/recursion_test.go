package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

type recordedCalls struct {
	written
	calls []syntax.Node
}

func (r *recordedCalls) Functions(n syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) {
	r.calls = append(r.calls, n)
	fns, ok, _ := r.written.Functions(n)
	return fns, ok, []resolve.Assumption{{At: n, Name: n.Name(), Reason: resolve.CodeRan}}
}

// Every caller needs the same conservative answer for a self-call. A cycle
// through another function or a depth cutoff depends on the caller.
func TestRecursiveSummaryReuse(t *testing.T) {
	for _, surface := range language.Surfaces() {
		for _, c := range []struct {
			name  string
			depth int
			body  []draft
			reuse bool
		}{
			{"direct", 0, []draft{on("visit")}, true},
			{"mutual", 0, []draft{on("via")}, false},
			{"both", 0, []draft{on("via"), on("visit")}, false},
			{"depth", maxDepth, []draft{on("visit")}, false},
		} {
			t.Run(surface.Name+"/"+c.name, func(t *testing.T) {
				tree := st.File(t, surface, "example",
					st.Func("first", on("visit")), st.Func("second", on("visit")),
					st.Func("visit", c.body...), st.Func("via", on("visit")))
				items := tree.Root().All(syntax.PartItems)
				r := &recordedCalls{written: newWritten(tree.Root())}
				l := with(r)
				read := func(fn syntax.Node, depth int) []resolve.Assumption {
					b := &summarizer{Lowerer: l, rules: &surface.Rules, depth: depth, partial: map[syntax.Node]*summary{}}
					s := b.summarize(fn)
					if s.acts != perhaps || !s.hides || !s.callsBack || s.total || s.deep != (depth == maxDepth) {
						t.Fatalf("lost uncertainty in %s: %+v", fn.Name(), s)
					}
					return s.relies.Items()
				}
				first := read(items[0], c.depth)
				r.calls = nil
				second := read(items[1], 0)
				if len(r.calls) == 0 || (len(r.calls) == 1) != c.reuse {
					t.Fatalf("second caller resolved %d calls, want reuse=%v", len(r.calls), c.reuse)
				}
				if len(first) == 0 || len(second) < 2 || second[0].At != r.calls[0] || c.depth == 0 && !slices.Equal(first[1:], second[1:]) {
					t.Fatalf("call assumptions changed: %v then %v", first, second)
				}
			})
		}
	}
}
