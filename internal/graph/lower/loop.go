package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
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
	guard := l.value(over)
	if n, ok := l.whole(guard); ok {
		l.counts(guard, max(0, n)) // a loop over a number counts up to it
	}
	l.facts.Collection = l.collectionAt(over)
	l.fails("iterate", over)
	spread{&l.state}.wentThrough(guard)
	return l.repeat(guard, func() {
		if t := l.n.One(syntax.PartTarget); t.Valid() {
			l.place(t, guard)
		}
		l.eval(l.n.One(syntax.PartBody))
	})
}

// place gives the targets of a loop the element, its key, or both.
func (l *looping) place(t syntax.Node, guard *graph.Value) {
	by := l.n.Attr(syntax.AttrBinds)
	switch {
	case t.Kind() == syntax.Binding:
		for _, x := range t.All(syntax.PartTargets) {
			l.place(x, guard)
		}
	case t.Kind() == syntax.Entry && t.One(syntax.PartKey).Valid():
		l.bind(t.One(syntax.PartKey), l.key(guard))
		l.bind(t.One(syntax.PartValue), l.facts.Element)
	case by == string(language.Key) || by == "" && l.rules.LoopSingle == language.Key:
		l.facts.Element = l.key(guard) // the body gets nothing else of the element
		l.bind(t, l.facts.Element)
	default:
		l.bind(t, l.single(guard))
	}
}

// key is the place of the element that the body is read for.
func (l *looping) key(guard *graph.Value) *graph.Value {
	if items := l.items(guard); len(items) == 1 {
		switch p := items[0]; {
		case p.Kind != pairKind && guard.Name == "list":
			return l.literal(l.n, syntax.LiteralValue{Form: "number", Value: "0", Complete: true})
		case p.Kind == pairKind && len(p.Args) == 2:
			return p.Args[0]
		}
	}
	return l.derived(l.n, "key", guard)
}

// single is what one variable gets. Whether that is the key or the value of an
// entry depends on what the language iterates over.
func (l *looping) single(guard *graph.Value) *graph.Value {
	if items := l.items(guard); len(items) == 1 && items[0].Kind == pairKind {
		return l.derived(l.n, "member", guard)
	}
	return l.facts.Element
}

// repeat runs a body for each element of a value.
func (l *looping) repeat(guard *graph.Value, body func()) flow {
	l.facts.Guard, l.facts.Items = guard, true
	least, most := l.size(guard)
	unsure := least == 0 && most != 0 && !l.mayBeEmpty(guard, map[*graph.Value]bool{})
	if unsure && guard != nil {
		guard.Iterates(least, most)
	}
	if unsure {
		l.tell(unknown{reason: "how many elements a value has", at: l.n, extent: graph.VariableExtent, ofPath: true})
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
	if guard != nil {
		l.someOf[l.facts.Element] = guard
		l.stated(l.facts.Element, l.elementType(l.about[l.pointee(guard)].typ))
	}
	if items := l.items(guard); len(items) == 1 {
		l.facts.Element = items[0]
		if items[0].Kind == pairKind {
			l.facts.Element = items[0].Args[len(items[0].Args)-1]
		}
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
	test := l.n.One(syntax.PartTest)
	writes := l.writesKnown(test)
	l.carried()
	ended := flow{env: base.push()}
	first := l.n.Attr(syntax.AttrTests) != "after"
	decide := func() {
		if !test.Valid() && leftOut(l.n) {
			return
		}
		l.facts.Guard = l.value(test)
		yes, no := l.split(l.facts.Guard)
		if l.n.Attr(syntax.AttrForm) == "until" {
			yes, no = no, yes
		}
		if first && writes {
			no = no.doubtful()
			l.tell(unknown{reason: "what a condition finds in the first round after its own write", at: test, extent: graph.VariableExtent, ofPath: true})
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
	if test.Valid() || !leftOut(l.n) {
		if !first {
			decide()
		} else {
			ended = l.join(base, ended, l.now)
		}
	}
	l.now = broken
	return ended
}

// writesKnown says that a condition writes a variable whose value the source
// shows. It may then hold in the first round whatever it finds in a later one.
func (l *looping) writesKnown(test syntax.Node) bool {
	if !test.Valid() {
		return false
	}
	does := l.codeOf(test)
	writes := slices.Concat(l.Touches(test).Writes, does.writes)
	for _, c := range does.changes {
		if c.of == aVariable {
			writes = append(writes, c.name)
		}
	}
	return slices.ContainsFunc(writes, func(b resolve.Binding) bool {
		v := l.now.env.get(l.slotOf(b))
		return v != nil && l.about[v].literal != nil
	})
}

// iteration runs a body. A continue reaches its end, and a break is returned.
func (l *looping) iteration(base *env, body func()) flow {
	from, unknowns := len(l.test.Checks), len(l.test.Unknowns)
	out := l.exits(func() { l.in("loop", l.n, true, body) })
	l.facts.Checks = slices.Clone(l.test.Checks[from:])
	l.facts.Closed = graph.HoldNoCheck(l.test.Unknowns[unknowns:])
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

// carried makes what the loop writes unknown at the start of its body, and what
// the calls in it do as well.
func (l *looping) carried() {
	does := l.codeOf(l.n)
	seen := map[*slot]bool{}
	for _, b := range slices.Concat(l.Touches(l.n).Writes, does.writes) {
		s := l.slotOf(b)
		before := l.now.env.get(s)
		if before == nil || seen[s] {
			continue
		}
		seen[s] = true
		l.set(s, l.keep(&graph.Value{Span: before.Span, Kind: joinKind, Raw: before.Raw, Type: before.Type, Unknown: true, Deps: []*graph.Value{before}}))
	}
	if len(does.changes) == 0 && !does.open {
		return
	}
	by := l.made(l.n, "id")
	by.Unknown = true
	w := spread{&l.state}
	w.done(does.changes, by, func(c changing) []*graph.Value {
		switch c.of {
		case itself:
			return []*graph.Value{l.frame.self}
		case aVariable:
			v := l.now.env.get(l.slotOf(c.name))
			if v != nil && l.about[v].runs != nil {
				w.runsLater(l.about[v].runs, by)
			}
			return []*graph.Value{v}
		}
		return nil
	})
	if does.open {
		w.elsewhere(by)
	}
}

// mayBeEmpty says that nothing in the source speaks against a value without
// elements. That holds for what the test is given and for a call that nothing
// describes. Where the source has the elements, and only this reading does not
// follow them, it is not known.
func (w *knowledge) mayBeEmpty(v *graph.Value, seen map[*graph.Value]bool) bool {
	switch {
	case v == nil || v.Unknown:
		return false
	case seen[v]:
		return true // or the answer is no already
	case v.IterKind == graph.IteratorUnknown:
		return false
	case v.IterKind != graph.IteratorNone:
		seen[v] = true
		return !slices.ContainsFunc(v.IterSources, func(of *graph.Value) bool {
			least, _ := w.size(of)
			return least == 0 && !w.mayBeEmpty(of, seen)
		})
	case v.Kind == "id":
		return !w.about[v].outside
	case v.Kind == "comprehension" && len(v.Args) > 0:
		return w.mayBeEmpty(v.Args[0], seen)
	case v.Kind != "call" || v.Origin == nil || !v.Origin.Unknown || v.Origin.Target != "":
		return false
	case v.Receiver != nil:
		least, _ := w.size(v.Receiver)
		return least == 0
	}
	return true
}
