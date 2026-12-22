package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// loop reads the body once, for an iteration that stands for all of them. What
// the body writes is therefore unknown where an earlier iteration could have
// written it.
func (w *walker) loop(n syntax.Node) *graph.Value {
	base := w.fork()
	for _, i := range n.All(syntax.PartInit) {
		w.run(i)
	}
	l := &graph.Loop{Span: w.span(n)}
	w.test.Loops = append(w.test.Loops, l)
	after := n.One(syntax.PartOtherwise)
	to := &target{node: n, frame: w.frame, breaks: true, continues: true}
	w.targets = append(w.targets, to)
	var ended flow
	if over := n.One(syntax.PartOver); over.Valid() {
		ended = w.each(n, over, l, to)
	} else {
		ended = w.while(n, l, to)
	}
	w.targets = w.targets[:len(w.targets)-1]
	broken := w.now
	w.now = ended
	if after.Valid() {
		w.run(after)
	}
	w.now = w.join(base, w.now, broken)
	return nil
}

// each iterates over a value. It returns the flow of the loop that ran to its
// end and leaves the flow of a break in now.
func (w *walker) each(n, over syntax.Node, l *graph.Loop, to *target) flow {
	guard := w.eval(over)
	l.Guard, l.Items = guard, true
	at := w.span(over)
	l.Collection = &at
	w.fails("iterate", over)
	least, most := w.size(guard)
	base := w.fork()
	none := flow{env: base.push()}
	if least == 0 {
		none.paths = slices.Clone(w.now.paths)
		for i := range none.paths {
			w.recordOn(&none.paths[i], &graph.Visit{Loop: l})
		}
	}
	if most == 0 {
		w.now = flow{env: base.push()}
	}
	if most != 1 {
		w.carried(n)
	}
	l.Element = w.keep(&graph.Value{Span: w.span(n), Kind: "member", Name: "item", Args: []*graph.Value{guard}, Deps: []*graph.Value{guard}})
	if items := w.items(guard); len(items) == 1 {
		l.Element = items[0]
	}
	w.record(&graph.Visit{Loop: l, Iterations: 1})
	broken := w.iteration(n, l, to, base, func() {
		if t := n.One(syntax.PartTarget); t.Valid() {
			w.bind(t, l.Element)
		}
		w.eval(n.One(syntax.PartBody))
	})
	ended := w.join(base, none, w.now)
	w.now = broken
	return ended
}

// while repeats as long as a condition holds, or without end.
func (w *walker) while(n syntax.Node, l *graph.Loop, to *target) flow {
	base := w.fork()
	w.carried(n)
	test := n.One(syntax.PartTest)
	ended := flow{env: base.push()}
	first := n.Attr(syntax.AttrTests) != "after"
	decide := func() {
		if !test.Valid() {
			return
		}
		l.Guard = w.eval(test)
		yes, no := w.split(l.Guard)
		if n.Attr(syntax.AttrForm) == "until" {
			yes, no = no, yes
		}
		ended, w.now = w.join(base, ended, no), yes
	}
	if first {
		decide()
	}
	w.record(&graph.Visit{Loop: l, Iterations: 1})
	broken := w.iteration(n, l, to, base, func() {
		w.eval(n.One(syntax.PartBody))
	})
	for _, s := range n.All(syntax.PartStep) {
		w.run(s)
	}
	if test.Valid() {
		if !first {
			decide()
		} else {
			ended = w.join(base, ended, w.now)
		}
	}
	w.now = broken
	return ended
}

// iteration runs a body. A continue reaches its end, and a break is returned.
func (w *walker) iteration(n syntax.Node, l *graph.Loop, to *target, base *env, body func()) flow {
	from := len(w.test.Checks)
	out := w.exits(func() { w.in("loop", n, true, body) })
	l.Checks = slices.Clone(w.test.Checks[from:])
	var broken []flow
	out = slices.DeleteFunc(out, func(l leaving) bool {
		if l.to == to && l.by == byBreak {
			broken = append(broken, l.flow)
			return true
		}
		return false
	})
	w.take(base, out, func(l *leaving) bool { return l.to == to })
	return w.join(base, append(broken, flow{env: base.push()})...)
}

// carried makes what the loop writes unknown at the start of its body.
func (w *walker) carried(n syntax.Node) {
	for _, b := range w.Touches(n).Writes {
		s := w.slotOf(b)
		before := w.now.env.get(s)
		if before == nil {
			continue
		}
		w.set(s, w.keep(&graph.Value{Span: before.Span, Kind: joinKind, Raw: before.Raw, Type: before.Type, Unknown: true, Deps: []*graph.Value{before}}))
	}
}

// size bounds how many elements a value has. most is -1 if nothing is known.
func (w *walker) size(v *graph.Value) (least, most int) {
	if v == nil || v.Kind != collectionKind {
		return 0, -1
	}
	for _, a := range v.Args {
		if a.Kind == spreadKind {
			return min(1, len(v.Args)-1), -1
		}
	}
	return len(v.Args), len(v.Args)
}

func (w *walker) items(v *graph.Value) []*graph.Value {
	if _, most := w.size(v); most < 0 {
		return nil
	}
	return v.Args
}
