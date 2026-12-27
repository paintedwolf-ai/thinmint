package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A single body can be followed like a function only when substituting
// arguments never changes whether or how often their effects run.
func (w *walker) directMacro(n syntax.Node) bool {
	for _, a := range n.All(syntax.PartArguments) {
		if v := a.One(syntax.PartValue); !v.Valid() || v.Kind() != syntax.Literal {
			return false
		}
	}
	fns, complete, _ := w.Functions(n.One(syntax.PartCallee))
	if !complete || len(fns) != 1 {
		return false
	}
	fn := fns[0]
	body := fn.One(syntax.PartBody)
	if fn.Attr(syntax.AttrSpace) != "macro" || !body.Valid() || body.Kind() != syntax.Block ||
		len(fn.All(syntax.PartParameters)) != len(n.All(syntax.PartArguments)) {
		return false
	}
	s := w.summary(fn)
	return !s.open && !s.hides
}

// The arguments are tokens. Expansion can discard them, capture local
// variables or return from the surrounding function.
func (w *walker) unexpanded(n syntax.Node) *graph.Value {
	c := call{walker: w, at: n}
	v := c.operation()
	v.Unknown, v.Origin.Unknown = true, true
	if !w.now.live() {
		return v
	}
	var roots []*graph.Value
	slots := w.variables()
	for _, s := range slots {
		roots = append(roots, w.now.env.get(s))
	}
	reach := c.reachable(v, roots)
	w.unknown(unknown{at: n, call: v.Origin, extent: graph.ConstructExtent, reach: reach,
		reason: "the expansion of this macro is not known", mayCheck: true, mayExit: true, jumps: true})
	for _, s := range slots {
		spread{&w.state}.lose(s, v)
	}
	return v
}
