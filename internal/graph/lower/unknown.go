package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// unknown is source or a call that the walk does not understand, with what it
// can do. The two questions are kept apart: which values it reaches, and
// whether it can hold a check or leave.
type unknown struct {
	reason                   string
	at                       syntax.Node
	extent                   graph.Extent
	call                     *graph.Operation
	reach                    []*graph.Value
	mayCheck, mayExit, jumps bool
}

// unknown records what is not known. Where no path comes, it can do nothing.
func (w *walker) unknown(u unknown) {
	if !w.now.live() {
		return
	}
	out := &graph.Unknown{Reason: u.reason, Site: w.span(u.at), Extent: u.extent, Call: u.call, MayCheck: u.mayCheck, MayExit: u.mayExit, Jumps: u.jumps}
	for _, v := range u.reach {
		if v != nil && w.about[v].literal == nil && !slices.Contains(out.Reach, v) {
			out.Reach = append(out.Reach, v)
		}
	}
	w.test.Unknowns = append(w.test.Unknowns, out)
	if !slices.Contains(w.test.Reasons, u.reason) {
		w.test.Reasons = append(w.test.Reasons, u.reason)
	}
	if u.mayExit {
		w.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, u.at, nil)
	}
	if u.jumps {
		w.now.paths = slices.Clone(w.now.paths)
		for i := range w.now.paths {
			w.now.paths[i].unknown = true
		}
		w.changed(nil)
	}
}

// limit reports once that a bound was reached.
func (w *walker) limit(reason string) {
	if !w.reached[reason] {
		w.reached[reason] = true
		w.test.Unresolvable(reason)
	}
}

// exhausted counts the nodes that were read. After the bound nothing is read.
func (w *walker) exhausted() bool {
	w.nodes++
	if w.nodes <= maxNodes {
		return false
	}
	w.limit("size limit")
	return true
}

// opaque reads source that has no model, by the names and calls inside it.
func (w *walker) opaque(n syntax.Node) *graph.Value {
	return w.unread(n, n.Attr(syntax.AttrReason))
}

func (w *walker) unread(n syntax.Node, reason string) *graph.Value {
	touch := w.Touches(n)
	u := contents(n)
	u.reason, u.at, u.extent = reason, n, graph.VariableExtent
	for _, b := range slices.Concat(touch.Reads, touch.Captures) {
		u.reach = append(u.reach, w.now.env.get(w.slotOf(b)))
	}
	if !touch.Complete {
		for _, s := range w.variables() {
			u.reach = append(u.reach, w.now.env.get(s))
		}
	}
	switch {
	case u.jumps:
		u.extent = graph.ConstructExtent
	case u.mayCheck:
		u.extent = graph.CallExtent
	}
	v := w.derived(n, "opaque", slices.Clone(u.reach)...)
	v.Unknown = true
	w.unknown(u)
	for _, b := range touch.Writes {
		w.lose(w.slotOf(b), v)
	}
	if !touch.Complete {
		for _, s := range w.variables() {
			w.lose(s, v)
		}
	}
	return v
}

// contents says what source without a model could do, from what is inside it.
func contents(n syntax.Node) (u unknown) {
	for _, c := range n.Children() {
		in := contents(c)
		u.mayCheck, u.mayExit, u.jumps = u.mayCheck || in.mayCheck, u.mayExit || in.mayExit, u.jumps || in.jumps
	}
	switch n.Kind() {
	case syntax.Opaque, syntax.Loss:
		if !n.Has(syntax.IsComplete) {
			return unknown{mayCheck: true, mayExit: true, jumps: true}
		}
		u.jumps = u.jumps || n.Has(syntax.IsJumps)
		u.mayExit = u.mayExit || u.jumps
	case syntax.Exit:
		u.mayExit, u.jumps = true, true
	case syntax.Call:
		u.mayCheck, u.mayExit = true, true
	case syntax.Name, syntax.Literal, syntax.Block, syntax.Argument, syntax.Entry, syntax.Type, syntax.Lambda:
	default:
		u.mayExit = true
	}
	return u
}

// variables lists the slots of the frames that the current code sees and that
// hold something, in the order of their first use.
func (w *walker) variables() []*slot {
	var out []*slot
	for f := w.frame; f != nil; f = f.up {
		for _, s := range w.byFrame[f] {
			if w.now.env.get(s) != nil {
				out = append(out, s)
			}
		}
	}
	return out
}

// unresolved is a call without a row and without a function of the project. It
// may check, change or keep what it is given.
func (w *walker) unresolved(c call, reason string) *graph.Value {
	v := w.operation(c)
	v.Origin.Unknown = true
	reach := c.values()
	for r := c.receiver; r != nil; r = r.Receiver {
		reach = append(reach, r)
		if r.Origin != nil {
			reach = append(reach, r.Origin.Arguments...)
		}
	}
	for _, x := range slices.Clone(reach) {
		reach = append(reach, w.escape(x, v, 0)...)
	}
	w.unknown(unknown{reason: reason, at: c.at, extent: graph.CallExtent, call: v.Origin, reach: reach, mayCheck: true, mayExit: true})
	for _, x := range reach {
		w.loseMembers(x, v, map[*graph.Value]bool{})
	}
	for _, s := range slices.Clone(w.byFrame[w.globals]) {
		if s.written && w.now.env.get(s) != nil {
			w.lose(s, v)
		}
	}
	return v
}
