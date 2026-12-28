package lower

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// trial is one run of a test, with one row of inputs and all that the framework
// runs around it.
type trial struct {
	*walker
	*lifecycle.Test
	row    *lifecycle.Row
	self   *graph.Value                 // the object that the test and its hooks belong to
	filled map[syntax.Node]*graph.Value // what an annotation passes to the test
	given  map[syntax.Node]*slot        // later requests see mutations through earlier consumers
}

// inside is what a function runs where it hands over control: at one node, or
// at a yield.
type inside struct {
	at      syntax.Node
	run     func(v *graph.Value) *graph.Value
	handed  bool
	end     *target // terminal handoffs join like returns before the consumer runs
	several bool
	held    *cleaning // the ways out of it, until the function ends
}

func (in *inside) accepts(n syntax.Node) bool {
	return in != nil && !in.handed && (n == in.at || !in.at.Valid() && n.Kind() == syntax.Yield)
}

// walk reads a test and any tests it starts.
func (f *fileWalk) walk(t *lifecycle.Test, row *lifecycle.Row, index, budget int) *walker {
	surface := t.Declaration.Tree().Surface()
	relies := &resolve.Assumptions{}
	l := f.noting(relies)
	values := &maker{test: &graph.Test{Name: t.FullName(), Framework: t.Framework, Lang: surface.Name, Skipped: t.Runs.Never}, about: map[*graph.Value]about{}, budget: budget}
	// The maker counts work as it happens, even when a defect prevents
	// publishing the completed test and its Cost.
	if f.effort != nil {
		defer func() { f.effort.work -= values.cost.Work }()
	}
	places := newMemory()
	w := &walker{state{
		Lowerer:   l,
		relies:    relies,
		family:    &family{current: t, started: f.started, ran: map[*lifecycle.Test][]*graph.Test{}, perhaps: map[*graph.Test]bool{}},
		maker:     values,
		memory:    places,
		knowledge: knowledge{values, kinds{l.meanings, &surface.Rules, surface.Name}},
		scope: scope{
			ways:  ways{maker: values, memory: places, now: flow{paths: []path{{}}, env: &env{}}, bounds: bounds{reached: map[string]bool{}}},
			names: l.meanings,
		},
	}}
	if t.Framework != "" {
		w.runners = []string{t.Framework}
	}
	w.describes(t, row, index)
	w.region = w.newRegion("body", t.Declaration, nil)
	w.frame = w.globals
	(&trial{walker: w, Test: t, row: row, filled: map[syntax.Node]*graph.Value{}, given: map[syntax.Node]*slot{}}).run()
	body := t.Body
	if !body.Valid() {
		body = t.Declaration
	}
	finishCallGaps(w, t)
	closing{w}.closes(body)
	w.test.Cost.Work, w.test.Cost.Entered = w.cost.Work, w.cost.Entered
	return w
}

// describes names a test and says where it is.
func (w *state) describes(t *lifecycle.Test, row *lifecycle.Row, index int) {
	if row != nil {
		w.test.RowKind = graph.IndexedRow
		w.test.LiteralRowHash = row.LiteralHash
		w.test.Name += "[" + strconv.Itoa(index) + "]"
	} else if t.RowsUnknown || len(t.Rows) > 0 {
		w.test.RowKind = graph.UnidentifiedRows
	}
	w.test.Container = t.Container()
	w.test.Span = spanOf(t.Declaration)
	w.test.DeclarationHash = t.SourceHash()
}

// callGap tracks a handle-passing call that discovery could not follow, until
// lowering either follows the call or records it as unfollowed at the call site.
type callGap struct {
	gap        lifecycle.Gap
	followed   bool
	unfollowed bool
}

// leftOpen notes in the facts of a test what finding it did not settle, and what
// that relied on.
func (w *walker) leftOpen(t *lifecycle.Test) {
	for _, g := range t.Gaps {
		reason := g.Reason
		if reason == "" {
			reason = "something around the test is outside the tree"
		}
		if g.Call {
			if w.callGaps == nil {
				w.callGaps = map[syntax.Node]*callGap{}
			}
			w.callGaps[g.At] = &callGap{gap: lifecycle.Gap{At: g.At, Missing: g.Missing, Reason: reason, Call: true}}
			continue
		}
		if g.Values {
			w.unknown(unknown{reason: reason, at: g.At, extent: graph.VariableExtent})
			continue
		}
		w.unknown(unknown{reason: reason, at: g.At, extent: graph.DeclarationExtent, mayCheck: true, mayExit: !g.Rows})
	}
	if t.Lenient != nil && !t.Lenient.Never {
		w.unknown(unknown{reason: "a failure may be tolerated", at: t.Declaration, extent: graph.DeclarationExtent})
	}
	w.relies.Add(t.Assumed...)
}

// takeUnfollowedCallGap marks a discovery call gap as unfollowed at the call
// site and returns its reason so the caller records the unknown once.
func takeUnfollowedCallGap(w *walker, at syntax.Node) (string, bool) {
	cg := w.callGaps[at]
	if cg == nil {
		return "", false
	}
	cg.unfollowed = true
	return cg.gap.Reason, true
}

// callGapFollowed records a discovery call gap at VariableExtent once lowering
// has followed the call completely.
func callGapFollowed(w *walker, at syntax.Node, live bool) {
	cg := w.callGaps[at]
	if cg == nil || cg.unfollowed || cg.followed || !live {
		return
	}
	cg.followed = true
	if w.now.live() {
		w.unknown(unknown{reason: cg.gap.Reason, at: cg.gap.At, extent: graph.VariableExtent})
	} else {
		w.test.Record(&graph.Unknown{Reason: cg.gap.Reason, Site: spanOf(cg.gap.At), Extent: graph.VariableExtent})
	}
}

// finishCallGaps keeps any discovery call gap conservative if lowering never
// reached and followed the call.
func finishCallGaps(w *walker, t *lifecycle.Test) {
	for _, g := range t.Gaps {
		if !g.Call {
			continue
		}
		cg := w.callGaps[g.At]
		if cg == nil || cg.followed || cg.unfollowed {
			continue
		}
		if w.now.live() {
			w.unknown(unknown{reason: cg.gap.Reason, at: cg.gap.At, extent: graph.DeclarationExtent, mayCheck: true, mayExit: true})
		} else {
			w.test.Record(&graph.Unknown{Reason: cg.gap.Reason, Site: spanOf(cg.gap.At), Extent: graph.DeclarationExtent, MayCheck: true, MayExit: true})
		}
	}
}

func (t *trial) run() {
	t.leftOpen(t.Test)
	t.fileCode()
	t.annotations()
	t.gate()
	if n := len(t.Scopes); n > 0 && t.Scopes[n-1].Node.Kind() == syntax.Class {
		class := t.Scopes[n-1].Node
		// One instance serves the test and its hooks. Anchor it at the test's
		// receiver, not the class extent which includes unrelated siblings.
		at := t.Declaration
		if fn := functionAround(t.Body); fn.Valid() {
			if receiver, _ := t.methodParameters(t.rules, fn, true); receiver.Valid() {
				at = receiver
			}
		}
		t.self = t.keep(&graph.Value{Span: spanOf(at), Kind: "id", Raw: "<" + class.Name() + " instance>"})
		t.self.Truth = truthWhen(t.objectAlwaysTruthy(), graph.ConstructedTruth)
		id := resolve.Identity{Outcome: resolve.Definite, Decl: class}
		t.about[t.self] = about{instance: &id}
	}
	t.afterwards(func() { t.level(t.Before, t.After) })
	t.printed()
}

// fileCode runs the statements of the file that can end or skip its tests.
func (t *trial) fileCode() {
	for _, n := range t.Declaration.Tree().Root().All(syntax.PartItems) {
		if t.skipsAt(n) {
			t.walker.run(n)
		}
	}
}

// skipsAt says that a statement holds a call that skips, outside every
// function.
func (t *trial) skipsAt(n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Function, syntax.Lambda, syntax.Class:
		return false
	case syntax.Call:
		if e, ok := t.asRow(n); ok && slices.ContainsFunc(e.Steps, func(s checks.Step) bool { return s.Row.Effect == "skip" }) {
			return true
		}
	}
	return slices.ContainsFunc(n.Children(), t.skipsAt)
}

// annotations reads the rows of what stands on the test and on the classes
// around it, where a row does more than the lifecycle says.
func (t *trial) annotations() {
	for _, a := range t.annotated() {
		if e, ok := t.asRow(a); ok && !slices.ContainsFunc(e.Steps, ofDouble) && slices.ContainsFunc(e.Steps, open) {
			t.reading().steps(a, e)
		}
	}
}

// annotated lists what stands on the test and on the classes around it, from
// the nearest to the furthest.
func (t *trial) annotated() []syntax.Node {
	on := []syntax.Node{t.Declaration}
	for _, s := range slices.Backward(t.Scopes) {
		on = append(on, s.Node)
	}
	var out []syntax.Node
	for _, n := range on {
		if !n.Valid() || n.Kind() == syntax.Module {
			continue
		}
		for _, a := range slices.Backward(n.All(syntax.PartAnnotations)) {
			if v := a.One(syntax.PartValue); v.Valid() {
				out = append(out, v)
			}
		}
	}
	return out
}

// replaced keeps the doubles that annotations make in place while the test
// runs. The nearest one begins first.
func (t *trial) replaced(run func()) {
	var made []*double
	for _, a := range t.annotated() {
		if a.Kind() == syntax.Call {
			if e, ok := t.asRow(a); !ok || !slices.ContainsFunc(e.Steps, ofDouble) {
				continue
			}
		} else if a.Kind() != syntax.Name {
			continue
		}
		for _, d := range (stage{&t.state}).among(t.eval(a), map[*graph.Value]bool{}) {
			if !slices.Contains(made, d) {
				made = append(made, d)
			}
			t.filled[a], t.filled[a.Parent()] = d.value, d.value
		}
	}
	if len(made) == 0 {
		run()
		return
	}
	t.around(t.Declaration, made, run)
}

// gate leaves the test on every path where a condition keeps it from running.
func (t *trial) gate() {
	skip := func() { t.sometimes(func() { t.leave(leaving{by: bySkip, settled: true}, t.Declaration) }) }
	if t.Runs.Never {
		return
	}
	when := t.Runs.When
	if !t.Runs.Runs && len(when) == 0 {
		when = []lifecycle.Condition{{Is: true}}
	}
	for _, c := range when {
		var v *graph.Value
		if c.Build() {
			v = t.made(c.At, "id")
			v.Unknown = true
		} else {
			v = t.eval(c.At)
		}
		if v == nil {
			v = t.made(t.Declaration, "id")
			v.Unknown = true
		}
		base := t.fork()
		runs, not := t.split(v)
		if !c.Is {
			runs, not = not, runs
		}
		t.now = not
		skip()
		t.now = t.join(base, runs)
	}
}

// level runs the hooks before the test, the test, and the hooks after it, which
// also run if the test leaves. A hook that runs around the test holds all that
// is further in.
func (t *trial) level(before, after []lifecycle.Hook) {
	base := t.fork()
	inner := func() { t.body() }
	for i, h := range before {
		if !h.Around.Valid() && !h.Provider.Valid() {
			t.hook(h, nil)
			t.afterHook(h)
			continue
		}
		within, outer := after, []lifecycle.Hook(nil)
		if h.Around.Valid() {
			if at := slices.IndexFunc(after, func(a lifecycle.Hook) bool { return a.Around == h.Around }); at >= 0 {
				within, outer = after[:at], after[at+1:]
			}
		}
		after = outer
		inner = func() {
			if h.Provider.Valid() {
				in := lifecycle.Input{Provider: h.Provider, Shared: h.Shared, Inputs: h.Inputs}
				t.inputs([]lifecycle.Input{in}, func() { t.level(before[i+1:], within) })
				return
			}
			in := &inside{at: h.Around, run: func(*graph.Value) *graph.Value {
				t.sharedGlobals(h)
				t.level(before[i+1:], within)
				return nil
			}}
			t.hook(h, in)
			if !in.handed {
				t.unknown(unknown{reason: "where a hook runs the test", at: h.Body, extent: graph.DeclarationExtent, mayCheck: true, mayExit: true})
				in.run(nil)
			}
		}
		break
	}
	if len(after) == 0 {
		inner()
		return
	}
	out := t.watch(t.Declaration, inner)
	t.cleanup(base, out, func() {
		for _, h := range after {
			t.in("cleanup", h.Body, false, func() { t.hook(h, nil) })
		}
	})
}

func (t *trial) afterHook(h lifecycle.Hook) {
	t.sharedGlobals(h)
	if h.Shared && t.self != nil {
		// A prior test could mutate values stored by class setup.
		spread{&t.state}.mutation().loseInside(t.self, t.priorUse(h.Body))
	}
}

// sharedGlobals forgets values that an earlier run can change.
func (t *trial) sharedGlobals(h lifecycle.Hook) {
	if !h.Shared || len(t.byFrame[t.globals]) == 0 {
		return
	}
	changed, complete := t.scan.SharedWrites(h, t.Declaration.Tree())
	var by *graph.Value
	for _, s := range t.byFrame[t.globals] {
		if !changed[s.name] && (complete || !t.canChange(s)) {
			continue
		}
		if v := t.now.env.get(s); v != nil {
			if by == nil {
				by = t.priorUse(h.Body)
			}
			spread{&t.state}.mutation().loseMembers(v, by)
			// Mutating a member touches its container too. Keep a proven
			// namespace binding when no code can replace the binding itself.
			owner := t.about[v].namespace()
			if owner == nil || owner.Outcome != resolve.Definite || owner.Binding != s.name || t.canChange(s) {
				spread{&t.state}.lose(s, by)
			}
		}
	}
}

func (t *trial) hook(h lifecycle.Hook, in *inside) {
	f := &frame{function: functionAround(h.Body), up: t.globals, caller: t.globals, self: t.self, inside: in}
	result := t.runBody(f, h.Body, h.Result, func() *graph.Value {
		t.receive(f)
		var v *graph.Value
		t.inputs(h.Inputs, func() { v = t.ending(f.function, t.eval(h.Body)) })
		return v
	})
	t.judge(h.Body, h.Result, result)
}

// receive gives the parameter for the current object its value.
func (t *trial) receive(f *frame) {
	if r := f.function; r.Valid() && t.self != nil {
		call{walker: t.walker, at: r}.passSelf(&closure{node: r, self: t.self})
	}
}

// body runs the test itself.
func (t *trial) body() {
	if !t.Body.Valid() {
		t.unknown(unknown{reason: "the body is outside the tree", at: t.Declaration, extent: graph.DeclarationExtent, mayCheck: true, mayExit: true})
		return
	}
	run := func() {
		f := &frame{function: functionAround(t.Body), up: t.globals, self: t.self}
		f.target = &target{node: f.function, frame: f}
		t.ends = f.target
		var v *graph.Value
		t.inputsOf(f, t.Inputs, t.row, func() {
			v = t.runBody(f, t.Body, t.Result, func() *graph.Value { return t.ending(f.function, t.eval(t.Body)) })
		})
		t.judge(t.Body, t.Result, v)
	}
	for _, s := range t.judged(checks.Expression{Steps: t.Expects}).Steps {
		body := run
		run = func() { t.reading().extent(s, false, body) }
	}
	t.replaced(run)
}

// inputsOf binds a test or provider in its own frame. The rest includes every
// consumer of the result, so a dependency resumes only after its last use.
func (t *trial) inputsOf(f *frame, inputs []lifecycle.Input, row *lifecycle.Row, rest func()) {
	outer := t.place
	t.place = place{frame: f}
	t.receive(f)
	t.bindRow(row)
	t.inputs(inputs, rest)
	t.place = outer
}

type rowSpecialization struct {
	slot  *slot
	prior *graph.Value
	at    int
	bound *graph.Value
}

func (w *walker) bindRow(row *lifecycle.Row) []rowSpecialization {
	if row == nil {
		return nil
	}
	var specs []rowSpecialization
	params := make([]graph.Parameter, len(row.Cells))
	for i, c := range row.Cells {
		v := w.eval(c.Value)
		if v == nil {
			v = w.made(row.At, "id")
			v.Unknown = true
		}
		params[i] = graph.Parameter{Value: v, Name: c.Name}
		if key := c.Key; key != nil {
			params[i].MapEntry = key.Map.Valid()
			if sp, ok := (binder{w}).bindKey(&params[i], key, c.Value); ok {
				specs = append(specs, sp)
			}
		}
		if c.Target.Valid() {
			if sp, ok := (binder{w}).bindRowTarget(&params[i], c.Target, c.Key, v); ok {
				specs = append(specs, sp)
			}
		}
	}
	// Order only the identity projection. Evaluate and bind in source order.
	if len(params) > 1 && params[0].Name != "" {
		slices.SortFunc(params, func(a, b graph.Parameter) int { return cmp.Compare(a.Name, b.Name) })
	}
	w.test.Parameters = params
	return specs
}

// Only specialize the loop item supplied by the loop, never a later write.
func (b binder) bindRowTarget(p *graph.Parameter, dst syntax.Node, k *lifecycle.LoopKey, v *graph.Value) (rowSpecialization, bool) {
	var matched *target
	for _, loop := range slices.Backward(b.targets) {
		if k != nil && loop.node == k.Loop {
			matched = loop
			break
		}
		if _, item := loop.node.IterationTargets(); item.Valid() && item == dst {
			matched = loop
			break
		}
	}
	if matched == nil {
		b.bind(dst, v)
		return rowSpecialization{}, false
	}
	name := dst
	if name.Kind() == syntax.Binding {
		name = name.One(syntax.PartTargets)
	}
	if name.Kind() != syntax.Name {
		b.bind(dst, v)
		return rowSpecialization{}, false
	}
	id := b.Identity(name).Binding
	if matched.item != nil && id.Scope.Valid() {
		s := b.slotOf(id)
		if cur, at, lost := b.now.env.last(s); len(lost) == 0 && cur == matched.item {
			b.bind(dst, v)
			return rowSpecialization{slot: s, prior: cur, at: at, bound: v}, true
		}
	}
	p.Value = b.made(dst, "id")
	p.Value.Unknown = true
	b.test.RowKind = graph.UnidentifiedRows
	b.test.LiteralRowHash = nil
	b.unknown(unknown{reason: "the loop item at registration is not established", at: dst, extent: graph.VariableExtent})
	return rowSpecialization{}, false
}

// A resolved item can come from a different literal. Never borrow its
// enclosing key or evaluate a key expression again at registration.
func (b binder) bindKey(p *graph.Parameter, k *lifecycle.LoopKey, item syntax.Node) (rowSpecialization, bool) {
	if p.MapEntry {
		entry := item.Parent()
		if !entry.Valid() || entry.Kind() != syntax.Entry || entry.Parent() != k.Map || entry.One(syntax.PartValue) != item {
			return rowSpecialization{}, false
		}
		key := entry.One(syntax.PartKey)
		if !key.Valid() || key.Kind() != syntax.Literal || !key.Literal().Complete {
			return rowSpecialization{}, false
		}
		p.Key = b.writtenLiteral(key)
		if !k.Target.Valid() {
			return rowSpecialization{}, false
		}
	}
	// Only specialize the value supplied by the loop, never a later write.
	for _, loop := range slices.Backward(b.targets) {
		if loop.node != k.Loop {
			continue
		}
		id := b.Identity(k.Target).Binding
		if loop.key == nil || !id.Scope.Valid() {
			break
		}
		s := b.slotOf(id)
		cur, at, lost := b.now.env.last(s)
		if len(lost) != 0 || cur != loop.key {
			break
		}
		if !p.MapEntry {
			p.Key = b.literal(k.Target, syntax.LiteralValue{Form: "number", Value: strconv.Itoa(k.Position), Complete: true})
		}
		b.bind(k.Target, p.Key)
		return rowSpecialization{slot: s, prior: cur, at: at, bound: p.Key}, true
	}
	b.test.RowKind = graph.UnidentifiedRows
	b.test.LiteralRowHash = nil
	b.unknown(unknown{reason: "the loop key at registration is not established", at: k.Target, extent: graph.VariableExtent})
	return rowSpecialization{}, false
}

// inputs gives each input its value and then runs the rest. A provider that
// yields runs the rest in its middle.
func (t *trial) inputs(inputs []lifecycle.Input, rest func()) {
	if len(inputs) == 0 {
		rest()
		return
	}
	in, place := inputs[0], t.place
	next := func(v *graph.Value) *graph.Value {
		outer := t.place
		t.place = place
		if v != nil && in.Target.Valid() {
			t.bind(in.Target, v)
		}
		t.inputs(inputs[1:], rest)
		t.place = outer
		return nil
	}
	if fn := in.Provider; fn.Valid() && (fn.Kind() == syntax.Function || fn.Kind() == syntax.Lambda) {
		if saved := t.given[fn]; saved != nil {
			next(t.now.env.get(saved))
			return
		}
		t.provider(in, func(v *graph.Value) *graph.Value {
			if in.Shared {
				v = t.usedBefore(v, in.Provider)
				for _, h := range t.Before {
					if h.Provider == fn {
						t.afterHook(h)
						break
					}
				}
			}
			saved := &slot{at: t.nextSlot()}
			t.set(saved, v)
			t.given[fn] = saved
			return next(v)
		})
		return
	}
	v := t.supplied(in)
	if in.Shared && in.Provider.Valid() && in.Through == "field" && t.mayChange(in.Target) {
		v = t.usedBefore(v, in.Provider)
	}
	next(v)
}

// mayChange says that something in the project may change what a field of a class
// holds. A call that gets it does, unless its row says that it only reads.
func (t *trial) mayChange(field syntax.Node) bool {
	calls, kept, _ := t.Kept(field)
	return !kept || slices.ContainsFunc(calls, func(call syntax.Node) bool {
		e, ok := t.asRow(call)
		return !ok || len(e.Gaps) > 0 || slices.ContainsFunc(e.Steps, func(s checks.Step) bool {
			return open(s) || !slices.Contains(reads, s.Row.Effect)
		})
	})
}

// reads are the effects of a row that leave alone what a call is given.
var reads = []string{"check", "comparison", "size", "text", "message", "pure", "quantifier"}

// usedBefore is a value that is made once for several tests. Any test before this
// one can have changed what is in it, but not which object it is.
func (t *trial) usedBefore(v *graph.Value, at syntax.Node) *graph.Value {
	if v == nil {
		return nil
	}
	s := t.temporary()
	t.set(s, v)
	spread{&t.state}.mutation().loseMembers(v, t.priorUse(at))
	return t.now.env.get(s)
}

func (t *trial) priorUse(at syntax.Node) *graph.Value {
	by := t.made(at, "id")
	by.Unknown = true
	return by
}

// supplied is the value of an input that no function of the project makes.
func (t *trial) supplied(in lifecycle.Input) *graph.Value {
	if in.Provider.Valid() {
		return t.eval(in.Provider)
	}
	if v := t.filled[in.Filled]; v != nil {
		return v
	}
	at := in.Target
	if !at.Valid() {
		at = t.Declaration
	}
	v := t.made(at, "id")
	v.Raw = in.Name
	if in.Provided == "" {
		v.Unknown = true
		return v
	}
	v.Truth = truthWhen(t.objectAlwaysTruthy(), graph.ConstructedTruth)
	v.TestingHandle = t.Handle(t.test.Lang, in.Provided)
	t.about[v] = about{instance: resolve.Provided(in.Provided), perTest: !in.Shared, supplier: in.Supplier}
	return v
}

func (t *trial) provider(in lifecycle.Input, next func(*graph.Value) *graph.Value) {
	f := &frame{function: in.Provider, up: t.globals, caller: t.globals, self: t.self}
	if s := t.summary(in.Provider); s.generates {
		f.inside = &inside{run: next, several: s.several}
		if s.several && s.terminal {
			f.inside.end = &target{node: in.Provider, frame: f}
		}
	}
	t.inputsOf(f, in.Inputs, nil, func() {
		v := t.activate(f, func() *graph.Value { return t.bodyOf(in.Provider) })
		if f.inside == nil || f.inside.end != nil && f.inside.handed {
			next(v)
		} else if !f.inside.handed {
			t.unknown(unknown{reason: "where a provider hands over its value", at: in.Provider, extent: graph.DeclarationExtent, mayCheck: true, mayExit: true})
			next(nil)
		}
	})
}

// printed checks the output that the declaration of the test states.
func (t *trial) printed() {
	if t.Prints == nil || !t.now.live() {
		return
	}
	c := t.newCheck(t.Declaration, "condition")
	c.Fatal = true
	t.record(c)
}

// A settling runner observes each return before it joins the other paths.
func (t *trial) runBody(f *frame, at syntax.Node, result lifecycle.Result, body func() *graph.Value) *graph.Value {
	if result == lifecycle.ResultSettles && t.rules.CallAsync == language.Eager {
		t.activateResult(f, body, func(v *graph.Value) { t.settle(at, v) })
		return nil
	}
	return t.activate(f, body)
}

func (t *trial) settle(at syntax.Node, v *graph.Value) {
	if v == nil || !t.now.live() {
		return
	}
	open := false
	if later := t.about[v].later; later != nil && later.eager {
		v = later.read(at)
		open = later.mayReject
	}
	if open || v != nil && t.about[v].literal == nil {
		t.record(unsettled{})
	}
	t.judge(at, lifecycle.ResultSettles, v)
}

// judge reads what the framework does with the value that the body returns.
func (t *trial) judge(at syntax.Node, result lifecycle.Result, v *graph.Value) {
	if v == nil || !t.now.live() {
		return
	}
	switch result {
	case lifecycle.ResultTruth:
		c := t.newCheck(at, "truthy", v)
		c.Fatal = true
		t.compared(c, v)
		t.record(c)
	case lifecycle.ResultFailure, lifecycle.ResultSettles, lifecycle.ResultUnknown:
		if t.about[v].literal == nil {
			t.unknown(unknown{reason: "the runner may reject the returned value", at: at, extent: graph.CallExtent, reach: []*graph.Value{v}, mayCheck: true, mayExit: true})
		}
	}
}
