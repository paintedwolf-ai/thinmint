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
	mayEmpty := least == 0 && most != 0 && l.mayBeEmpty(guard, map[*graph.Value]bool{})
	unsure := least == 0 && most != 0 && !mayEmpty
	if guard != nil {
		if mayEmpty {
			guard.MayBeEmpty()
		} else if unsure {
			guard.Iterates(least, most)
		}
	}
	if unsure {
		l.tell(unknown{reason: "how many elements a value has", at: l.n, extent: graph.VariableExtent, ofPath: true})
	}
	base := l.fork()
	wasDoubted := slices.ContainsFunc(l.now.paths, func(p path) bool { return p.doubted })
	none := flow{env: base.push()}
	if least == 0 {
		none.paths = slices.Clone(l.now.paths)
		for i := range none.paths {
			none.paths[i].unknown = none.paths[i].unknown || unsure
			none.paths[i].doubted = none.paths[i].doubted || unsure
			l.recordOn(&none.paths[i], &graph.Visit{Loop: l.facts})
		}
	}
	if most == 0 {
		l.now = flow{env: base.push()}
	} else if unsure {
		l.now.paths = slices.Clone(l.now.paths)
		for i := range l.now.paths {
			l.now.paths[i].doubted = true
		}
	}
	if most != 1 {
		l.carried()
	}
	l.facts.Element = l.keep(&graph.Value{Span: l.span(l.n), Kind: "member", Name: "item", Args: []*graph.Value{guard}, Deps: []*graph.Value{guard}})
	if guard != nil {
		l.someOf[l.facts.Element] = guard
	}
	if items := l.items(guard); len(items) == 1 {
		l.facts.Element = items[0]
		if items[0].Kind == pairKind {
			l.facts.Element = items[0].Args[len(items[0].Args)-1]
		}
	}
	l.record(&graph.Visit{Loop: l.facts, Iterations: 1})
	exitsBefore := len(l.out)
	broken := l.iteration(base, body)
	// When both 0-iteration and >=1-iteration outcomes reach the loop exit without
	// leaving the body, a check after the loop is reached regardless of iteration count.
	if unsure && !wasDoubted && none.live() && l.now.live() && len(l.out) == exitsBefore {
		for i := range none.paths {
			none.paths[i].doubted = false
		}
		for i := range l.now.paths {
			l.now.paths[i].doubted = false
		}
	}
	ended := l.join(base, none, l.now)
	l.now = broken
	return ended
}

// while repeats as long as a condition holds, or without end. The condition is
// asked first with the values from before the loop. That decides whether the body
// runs at all. What it finds in a later round is not known.
func (l *looping) while() flow {
	base := l.fork()
	test := l.n.One(syntax.PartTest)
	ended := flow{env: base.push()}
	first := l.n.Attr(syntax.AttrTests) != "after"
	decide := func() flow {
		if !test.Valid() && leftOut(l.n) {
			return flow{env: base.push()}
		}
		l.facts.Guard = l.value(test)
		yes, no := l.split(l.facts.Guard)
		if l.n.Attr(syntax.AttrForm) == "until" {
			yes, no = no, yes
		}
		l.now = yes
		return no
	}
	if first {
		counter := l.counter(test)
		ended = decide()
		if counter != nil {
			ended = l.withoutRound(ended, test)
		}
		l.carried()
		if counter != nil {
			l.facts.Element = l.now.env.get(counter)
		}
		if test.Valid() && !hasCall(test) { // a second reading would record its calls twice
			decide()
		}
	} else {
		l.carried()
	}
	l.record(&graph.Visit{Loop: l.facts, Iterations: 1})
	broken := l.iteration(base, func() {
		l.eval(l.n.One(syntax.PartBody))
	})
	for _, s := range l.n.All(syntax.PartStep) {
		l.run(s)
	}
	switch {
	case !first:
		ended = l.join(base, ended, decide())
	case test.Valid() || !leftOut(l.n):
		ended = l.join(base, ended, l.now)
	}
	l.now = broken
	return ended
}

func hasCall(n syntax.Node) bool {
	return n.Kind() == syntax.Call || slices.ContainsFunc(n.Children(), hasCall)
}

// counter is the variable that a condition asks for and that the loop changes,
// if the source shows the value that it starts with.
func (l *looping) counter(test syntax.Node) *slot {
	if !test.Valid() {
		return nil
	}
	asks, does := l.Touches(test).Reads, l.codeOf(l.n)
	writes := slices.Concat(l.writes(), does.writes)
	for _, c := range does.changes {
		if c.of == aVariable {
			writes = append(writes, c.name)
		}
	}
	for _, b := range writes {
		if !slices.Contains(asks, b) {
			continue
		}
		s := l.slotOf(b)
		if v := l.now.env.get(s); v != nil && l.about[v].literal != nil {
			return s
		}
	}
	return nil
}

// withoutRound is the way on which a loop that counts never runs its body. Where
// the first value does not decide the condition, the bound answers as a list
// would that is gone through.
func (l *looping) withoutRound(none flow, test syntax.Node) flow {
	none.paths = slices.Clone(none.paths)
	if none.live() && l.now.live() {
		least, most, bound := l.upTo(l.facts.Guard)
		switch {
		case least > 0:
			return flow{env: none.env}
		case most == 0:
			l.now = flow{env: l.now.env}
		case !l.mayBeEmpty(bound, map[*graph.Value]bool{}):
			none = none.doubtful().doubted()
			l.tell(unknown{reason: "whether a condition holds in the first round", at: test, extent: graph.VariableExtent, ofPath: true})
		}
	}
	for i := range none.paths {
		l.recordOn(&none.paths[i], &graph.Visit{Loop: l.facts})
	}
	return none
}

// upTo is how often a loop runs that counts from zero up to a bound, and what the
// bound is: a value, or the list whose size it is. most is below zero if nothing
// is known.
func (l *looping) upTo(guard *graph.Value) (least, most int, bound *graph.Value) {
	if guard == nil || guard.Kind != expressionKind || guard.Name != symbol(syntax.OpLt) || len(guard.Args) != 2 {
		return 0, -1, nil
	}
	bound = guard.Args[1]
	if bound.SizeOf == nil {
		return 0, -1, bound
	}
	if from, ok := l.whole(guard.Args[0]); !ok || from != 0 {
		return 0, -1, bound.SizeOf
	}
	least, most = l.size(bound.SizeOf)
	return least, most, bound.SizeOf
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

// writes lists the variables that one round can leave changed for the next, also
// those that the loop itself declares, as i in for i := 0; i < 3; i++.
func (l *looping) writes() []resolve.Binding {
	out := slices.Clone(l.Touches(l.n).Writes)
	for _, part := range []syntax.Part{syntax.PartTest, syntax.PartBody, syntax.PartStep} {
		for _, n := range l.n.All(part) {
			out = append(out, l.Touches(n).Writes...)
		}
	}
	return out
}

// carried makes what the loop writes unknown at the start of its body, and what
// the calls in it do as well.
func (l *looping) carried() {
	does := l.codeOf(l.n)
	seen := map[*slot]bool{}
	for _, b := range slices.Concat(l.writes(), does.writes) {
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

// mayBeEmpty says that the source shows that a value can have no elements, as
// the arguments that the test program is started with. Nothing says so of what a call gives that is not read, of what the
// test is given, or of a name that is not declared.
func (w *knowledge) mayBeEmpty(v *graph.Value, seen map[*graph.Value]bool) bool {
	if v == nil || v.IterKind == graph.IteratorUnknown || seen[v] {
		return false
	}
	seen[v] = true
	defer delete(seen, v)
	switch {
	case w.about[v].stands != nil:
		return w.mayBeEmpty(w.about[v].stands, seen)
	case v.Kind == "comprehension" && len(v.Args) > 0:
		return w.mayBeEmpty(v.Args[0], seen)
	case v.Origin != nil && v.Origin.Returned != nil:
		return w.mayBeEmpty(v.Origin.Returned, seen)
	case v.Unknown:
		return false
	case v.IterKind != graph.IteratorNone:
		return !slices.ContainsFunc(v.IterSources, func(of *graph.Value) bool {
			least, _ := w.size(of)
			return least == 0 && !w.mayBeEmpty(of, seen)
		})
	}
	return w.about[v].anySize
}
