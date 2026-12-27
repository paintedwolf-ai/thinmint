package lower

import (
	"math"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A single body can be followed like a function only when substituting
// arguments never changes whether or how often their effects run.
func (w *walker) directMacro(n syntax.Node) bool {
	for _, a := range n.All(syntax.PartArguments) {
		if v := a.One(syntax.PartValue); a.Label() != "" || !v.Valid() || v.Kind() != syntax.Literal {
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
	reach := c.reachable(v, w.captureRoots())
	w.loseCaptured(v)
	w.unknown(unknown{at: n, call: v.Origin, extent: graph.ConstructExtent, reach: reach,
		reason: "the expansion of this macro is not known", mayCheck: true, mayExit: true, jumps: true})
	return v
}

func (w *state) captureRoots() []*graph.Value {
	var roots []*graph.Value
	for f := w.frame; f != nil; f = f.up {
		for _, s := range w.byFrame[f] {
			if f == w.globals {
				roots = append(roots, w.now.env.get(s))
			} else if c := w.now.env.cell(s); c.slot != nil {
				roots = append(roots, c.value)
			} else if s.first != nil {
				roots = append(roots, s.first)
			}
		}
		// A prior expansion might also have written any of these values.
		// Share those writers instead of forcing a read of every local.
		if f.captures != nil {
			for _, x := range w.now.env.cell(f.captures.slot).loss.between(0, math.MaxInt) {
				roots = append(roots, x.all)
			}
		}
	}
	return roots
}

func (w *state) loseCaptured(v *graph.Value) {
	// reachable already loses mutable globals and the objects they hold.
	// An expansion can also write locals without passing them by address.
	for f := w.frame; f != nil && f != w.globals; f = f.up {
		slots := w.byFrame[f]
		if len(slots) == 0 {
			continue
		}
		if f.captures == nil {
			f.captures = &writings{}
		}
		for _, s := range slots[len(f.captures.places):] {
			w.includeWrite(f.captures, s)
		}
		w.loseSame(f.captures, v)
	}
}
