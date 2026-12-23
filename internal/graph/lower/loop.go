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
	l := &looping{w, n, &graph.Loop{Span: w.span(n)}, &target{node: n, frame: w.frame, breaks: true, continues: true}}
	w.test.Loops = append(w.test.Loops, l.facts)
	after := n.One(syntax.PartOtherwise)
	w.targets = append(w.targets, l.to)
	var ended flow
	if over := n.One(syntax.PartOver); over.Valid() {
		ended = l.each(over)
	} else {
		ended = l.while()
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

// looping is the reading of one loop.
type looping struct {
	*walker
	n     syntax.Node
	facts *graph.Loop
	to    *target
}

// each iterates over a value. It returns the flow of the loop that ran to its
// end and leaves the flow of a break in now.
func (l *looping) each(over syntax.Node) flow {
	guard := l.eval(over)
	at := l.span(over)
	l.facts.Collection = &at
	l.fails("iterate", over)
	return l.repeat(guard, func() {
		if t := l.n.One(syntax.PartTarget); t.Valid() {
			l.bind(t, l.facts.Element)
		}
		l.eval(l.n.One(syntax.PartBody))
	})
}

// repeat runs a body for each element of a value.
func (l *looping) repeat(guard *graph.Value, body func()) flow {
	l.facts.Guard, l.facts.Items = guard, true
	least, most := size(guard)
	unsure := least == 0 && most != 0 && !l.mayBeEmpty(guard)
	if unsure && guard != nil {
		guard.Iterates(least, most)
	}
	base := l.fork()
	none := flow{env: base.push()}
	if least == 0 {
		none.paths = slices.Clone(l.now.paths)
		for i := range none.paths {
			none.paths[i].unknown = none.paths[i].unknown || unsure
			l.recordOn(&none.paths[i], &graph.Visit{Loop: l.facts})
		}
	}
	if most == 0 {
		l.now = flow{env: base.push()}
	}
	if most != 1 {
		l.carried()
	}
	l.facts.Element = l.keep(&graph.Value{Span: l.span(l.n), Kind: "member", Name: "item", Args: []*graph.Value{guard}, Deps: []*graph.Value{guard}})
	if items := items(guard); len(items) == 1 {
		l.facts.Element = items[0]
	}
	l.record(&graph.Visit{Loop: l.facts, Iterations: 1})
	broken := l.iteration(base, body)
	ended := l.join(base, none, l.now)
	l.now = broken
	return ended
}

// while repeats as long as a condition holds, or without end.
func (l *looping) while() flow {
	base := l.fork()
	l.carried()
	test := l.n.One(syntax.PartTest)
	ended := flow{env: base.push()}
	first := l.n.Attr(syntax.AttrTests) != "after"
	decide := func() {
		if !test.Valid() {
			return
		}
		l.facts.Guard = l.eval(test)
		yes, no := l.split(l.facts.Guard)
		if l.n.Attr(syntax.AttrForm) == "until" {
			yes, no = no, yes
		}
		ended, l.now = l.join(base, ended, no), yes
	}
	if first {
		decide()
	}
	l.record(&graph.Visit{Loop: l.facts, Iterations: 1})
	broken := l.iteration(base, func() {
		l.eval(l.n.One(syntax.PartBody))
	})
	for _, s := range l.n.All(syntax.PartStep) {
		l.run(s)
	}
	if test.Valid() {
		if !first {
			decide()
		} else {
			ended = l.join(base, ended, l.now)
		}
	}
	l.now = broken
	return ended
}

// iteration runs a body. A continue reaches its end, and a break is returned.
func (l *looping) iteration(base *env, body func()) flow {
	from := len(l.test.Checks)
	out := l.exits(func() { l.in("loop", l.n, true, body) })
	l.facts.Checks = slices.Clone(l.test.Checks[from:])
	var broken []flow
	out = slices.DeleteFunc(out, func(x leaving) bool {
		if x.to == l.to && x.by == byBreak {
			broken = append(broken, x.flow)
			return true
		}
		return false
	})
	l.take(base, out, func(x *leaving) bool { return x.to == l.to })
	return l.join(base, append(broken, flow{env: base.push()})...)
}

// carried makes what the loop writes unknown at the start of its body.
func (l *looping) carried() {
	for _, b := range l.Touches(l.n).Writes {
		s := l.slotOf(b)
		before := l.now.env.get(s)
		if before == nil {
			continue
		}
		l.set(s, l.keep(&graph.Value{Span: before.Span, Kind: joinKind, Raw: before.Raw, Type: before.Type, Unknown: true, Deps: []*graph.Value{before}}))
	}
}

// size bounds how many elements a value has. most is -1 if nothing is known.
func size(v *graph.Value) (least, most int) {
	switch {
	case v == nil:
		return 0, -1
	case v.Origin != nil && v.Origin.Returned != nil && v.Origin.Returned.Kind == collectionKind:
		return size(v.Origin.Returned)
	case v.IterKind == graph.IteratorStrictZip:
		// It fails if the sizes differ, so what is known of one holds for all.
		most = -1
		for _, of := range v.IterSources {
			l, m := size(of)
			least = max(least, l)
			if m >= 0 {
				most = m
			}
		}
		return least, most
	case v.IterKind != graph.IteratorNone && v.IterKind != graph.IteratorUnknown:
		return shortest(v.IterSources)
	case v.Text != nil:
		if *v.Text == "" {
			return 0, 0
		}
		return 1, -1
	case v.Kind != collectionKind:
		return 0, -1
	}
	for _, a := range v.Args {
		if a.Kind == spreadKind {
			return min(1, len(v.Args)-1), -1
		}
	}
	return len(v.Args), len(v.Args)
}

// shortest is the size of values that are gone through side by side.
func shortest(values []*graph.Value) (least, most int) {
	most = -1
	for i, v := range values {
		l, m := size(v)
		if i == 0 || l < least {
			least = l
		}
		if m >= 0 && (most < 0 || m < most) {
			most = m
		}
	}
	return least, most
}

func items(v *graph.Value) []*graph.Value {
	if _, most := size(v); most < 0 || v.Kind != collectionKind {
		return nil
	}
	return v.Args
}

// mayBeEmpty says that nothing in the source speaks against a value without
// elements. That holds for what the test is given and for a call that nothing
// describes. Where the source has the elements, and only this reading does not
// follow them, it is not known.
func (w *state) mayBeEmpty(v *graph.Value) bool {
	switch {
	case v == nil || v.Unknown:
		return false
	case v.IterKind == graph.IteratorUnknown:
		return false
	case v.IterKind != graph.IteratorNone:
		return !slices.ContainsFunc(v.IterSources, func(of *graph.Value) bool {
			least, _ := size(of)
			return least == 0 && !w.mayBeEmpty(of)
		})
	case v.Kind == "id":
		return !w.about[v].outside
	case v.Kind == "comprehension" && len(v.Args) > 0:
		return w.mayBeEmpty(v.Args[0])
	case v.Kind != "call" || v.Origin == nil || !v.Origin.Unknown || v.Origin.Target != "":
		return false
	case v.Receiver != nil:
		least, _ := size(v.Receiver)
		return least == 0
	}
	return true
}
