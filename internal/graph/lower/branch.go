package lower

import (
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// branch evaluates a choice between arms. As an expression it has the value of
// the arm that is taken.
func (w *walker) branch(n syntax.Node) *graph.Value {
	b := &branching{walker: w, n: n, base: w.fork(), result: w.temporary()}
	if s := n.One(syntax.PartSubject); s.Valid() {
		b.subject = w.value(s)
	}
	arms := b.arms()
	if n.Has(syntax.IsBreakable) {
		to := &target{node: n, frame: w.frame, breaks: true}
		w.targets = append(w.targets, to)
		out := w.exits(arms)
		w.targets = w.targets[:len(w.targets)-1]
		w.take(b.base, out, func(l *leaving) bool { return l.to == to })
	} else {
		arms()
	}
	return w.now.env.get(b.result)
}

// branching is the reading of one branch.
type branching struct {
	*walker
	n       syntax.Node
	subject *graph.Value
	base    *env
	result  *slot
}

func (b *branching) arms() func() {
	arms := b.n.All(syntax.PartArms)
	if b.n.Attr(syntax.AttrOrder) == "any" || b.n.Attr(syntax.AttrDecided) == "build" {
		return func() { b.anyArm(arms) }
	}
	// Excluded arms do not even participate in speculative reads of dead code.
	arms = slices.DeleteFunc(arms, func(arm syntax.Node) bool {
		keep, known := resolve.WithTests.Holds(arm.One(syntax.PartBuild))
		return known && !keep
	})
	return func() { b.firstArm(arms) }
}

// firstArm tries the arms in order. The default is tried last wherever it is
// written, and an arm that falls continues in the one written after it.
func (b *branching) firstArm(arms []syntax.Node) {
	entered := make([]flow, len(arms))
	guards := make([]*graph.Value, len(arms))
	certain := make([]bool, len(arms)) // no path goes on without the arm
	// Validate before splitting. A certain early match can consume every path.
	last := -1
	for i, arm := range arms {
		if !arm.One(syntax.PartTest).Valid() && !arm.One(syntax.PartPatterns).Valid() && leftOut(arm) && !arm.One(syntax.PartBuild).Valid() {
			if last >= 0 || arm.Kind() != syntax.Arm {
				b.set(b.result, b.unread(b.n, "a choice without a unique default arm"))
				return
			}
			last = i
		}
	}
	for i, arm := range arms {
		if i == last {
			continue
		}
		guards[i] = b.condition(arm)
		entered[i], b.now = b.split(guards[i])
		certain[i] = entered[i].live() && !b.now.live()
		if i == len(arms)-1 && last < 0 && certain[i] && b.takesAll(arm, guards[i]) {
			last, guards[i] = i, nil
		}
	}
	var ended []flow
	var otherwise *graph.Value // the condition that leads to the default
	if last >= 0 {
		if !certain[last] {
			entered[last] = b.now
		}
		otherwise = b.otherwise(arms[last], guards)
		certain[last] = true
		for i := range arms {
			certain[last] = certain[last] && (i == last || !entered[i].live())
		}
	} else {
		b.in("branch", b.n, true, func() {})
		ended = append(ended, b.now)
	}
	armSpans := make([]struct{ start, end int }, len(arms))
	var falling flow
	for i, arm := range arms {
		b.now = entered[i]
		if falling.live() {
			b.now = b.join(b.base, b.now, falling)
			falling = flow{}
		}
		var avoided *graph.Value
		if i == last && !slices.ContainsFunc(arms, func(a syntax.Node) bool { return a.Has(syntax.IsFalls) }) {
			avoided = otherwise
		}
		armSpans[i].start = len(b.out)
		checks := b.arm(arm, guards[i], avoided, certain[i])
		armSpans[i].end = len(b.out)
		if len(checks) > 0 {
			stated := guards[i : i+1]
			if i == last {
				stated = guards
			}
			b.recordOnOthers(checks, stated, entered[i+1:], ended)
			// Only record on earlier arm exits when the exit definitely evaluated
			// this check: arm i is the default (every earlier arm avoided it), or
			// the exit came from an earlier default (which checked all non-defaults).
			for k := 0; k < i; k++ {
				if i == last || k == last {
					for idx := armSpans[k].start; idx < armSpans[k].end; idx++ {
						b.recordOnOthers(checks, stated, []flow{b.out[idx].flow})
					}
				}
			}
		}
		if arm.Has(syntax.IsFalls) {
			falling = b.now
		} else {
			ended = append(ended, b.now)
		}
	}
	b.now = b.join(b.base, append(ended, falling)...)
}

// takesAll says that a pattern takes whatever the arms before it leave, as a
// default does.
func (b *branching) takesAll(arm syntax.Node, guard *graph.Value) bool {
	lit := b.about[guard].literal
	return lit != nil && lit.Form == "bool" && lit.Value == "true" && !arm.One(syntax.PartTest).Valid()
}

// leftOut says that a part which a node lacks is not in the source either, and
// was not merely left unread.
func leftOut(n syntax.Node) bool { return len(n.All(syntax.PartUnread)) == 0 }

// otherwise is true where none of the conditions is.
func (b *branching) otherwise(at syntax.Node, conditions []*graph.Value) *graph.Value {
	var one *graph.Value
	for _, c := range conditions {
		if c != nil {
			one = b.either(one, c, at)
		}
	}
	if one == nil {
		return nil
	}
	return b.expression(at, "!", one)
}

// recordOnOthers records the checks that a failing arm states on the paths that
// do not take the arm. What they state is then no choice of the test.
func (b *branching) recordOnOthers(checks []*graph.Check, stated []*graph.Value, groups ...[]flow) {
	for _, flows := range groups {
		for i := range flows {
			for j := range flows[i].paths {
				for _, guard := range stated {
					flows[i].paths[j].turned = flows[i].paths[j].turned.without(guard)
				}
				for _, c := range checks {
					b.recordOn(&flows[i].paths[j], c)
				}
			}
		}
	}
}

// anyArm is a choice that the source does not decide. Every arm may be taken,
// and with a decision of the build perhaps none.
func (b *branching) anyArm(arms []syntax.Node) {
	start := b.now
	covered := slices.ContainsFunc(arms, func(a syntax.Node) bool { return !a.One(syntax.PartTest).Valid() })
	var ended []flow
	if b.n.Attr(syntax.AttrDecided) != "build" {
		covered = true
	}
	for _, arm := range arms {
		which, known := b.built(arm)
		if known && !which {
			continue
		}
		b.now = flow{start.paths, start.env.push()}
		if !known {
			b.now.paths = slices.Clone(start.paths)
			if b.n.Attr(syntax.AttrDecided) == "build" {
				b.tell(unknown{reason: "code that only some builds have", at: arm, extent: graph.VariableExtent, ofPath: true})
				// The bypass or any later arm also depends on this build choice.
				for i := range b.now.paths {
					b.now.paths[i].unknown = true
				}
				start.paths = b.now.paths
			}
		}
		if test := arm.One(syntax.PartTest); test.Valid() && b.n.Attr(syntax.AttrDecided) != "build" {
			b.run(test) // what the arm waits for
		}
		b.arm(arm, nil, nil, false)
		ended = append(ended, b.now)
		if known {
			covered = true
			break
		}
	}
	if !covered {
		ended = append(ended, start)
	}
	b.now = b.join(b.base, ended...)
}

// built says whether the build is known to keep an arm.
func (b *branching) built(arm syntax.Node) (is, known bool) {
	if b.n.Attr(syntax.AttrDecided) != "build" {
		return false, false
	}
	test := arm.One(syntax.PartTest)
	if !test.Valid() {
		return false, false
	}
	return resolve.WithTests.Holds(test)
}

// arm runs one arm. If all it does is fail the test, it returns the checks of
// the conditions that avoid it. A certain failure is not a check. A default has
// no guard of its own, and otherwise says what leads to it.
func (b *branching) arm(arm syntax.Node, guard, otherwise *graph.Value, certain bool) []*graph.Check {
	if guard != nil {
		b.controls = append(b.controls, guard)
		defer func() { b.controls = b.controls[:len(b.controls)-1] }()
	}
	before, from := len(b.test.Checks), len(b.out)
	reached := b.now.live()
	b.level++
	defer func() { b.level-- }()
	b.now.paths = slices.Clone(b.now.paths)
	for i := range b.now.paths {
		b.now.paths[i].failed = min(b.now.paths[i].failed, b.level-1)
	}
	if !reached && guard != nil {
		// What a check states does not depend on a path that leads to it.
		priorMode := b.speculative
		b.speculative = true
		b.now.paths = []path{{}}
		unknowns, lost, limits := len(b.test.Unknowns), b.test.ParseLoss(), slices.Clone(b.test.Cost.Limits)
		prior := maps.Clone(b.reached)
		defer func() {
			b.speculative = priorMode
			b.out, b.now = b.out[:from], flow{env: b.now.env.push()}
			b.test.TruncateUnknowns(unknowns, lost)
			b.test.Cost.Limits, b.reached = limits, prior
			// The speculative arm still spent work and read nodes.
			b.stoppedReading()
		}()
	}
	region := b.in("branch", arm, true, func() {
		for _, p := range arm.All(syntax.PartPatterns) {
			b.bind(p, b.subject)
		}
		b.set(b.result, b.eval(arm.One(syntax.PartBody)))
	})
	if b.dependsOnEnd(guard) || b.dependsOnEnd(otherwise) {
		region.MayBe = "handler"
	}
	if guard == nil && reached {
		guard = otherwise
	}
	if guard == nil || certain || len(b.test.Checks) != before {
		return nil
	}
	return b.assertion(arm, guard, from, b.now.allFailed(b.level))
}

// allFailed says that every path has recorded a failure in this arm and goes on.
func (f flow) allFailed(arm int) bool {
	return f.live() && !slices.ContainsFunc(f.paths, func(p path) bool { return p.failed < arm })
}

// condition is the value that decides whether an arm is taken.
func (b *branching) condition(arm syntax.Node) *graph.Value {
	if test := arm.One(syntax.PartBuild); test.Valid() {
		if _, known := resolve.WithTests.Holds(test); !known {
			b.tell(unknown{reason: "code that only some builds have", at: arm, extent: graph.VariableExtent, ofPath: true})
			b.now = b.now.doubtful()
			v := b.made(test, "id")
			v.Unknown = true
			return operators{b.walker}.shortCircuit(syntax.OpAnd, arm, v, func() *graph.Value { return b.decides(arm) })
		}
	}
	guard := b.decides(arm)
	if guard == nil {
		guard = b.made(arm, "id")
		guard.Unknown = true
	}
	return guard
}

func (b *branching) decides(arm syntax.Node) *graph.Value {
	var guard *graph.Value
	for _, p := range arm.All(syntax.PartPatterns) {
		guard = b.either(guard, binder{b.walker}.matches(p, b.subject), p)
	}
	test := arm.One(syntax.PartTest)
	if !test.Valid() {
		return guard
	}
	if guard == nil {
		return b.eval(test)
	}
	for _, p := range arm.All(syntax.PartPatterns) {
		b.bind(p, b.subject)
	}
	return b.expression(arm, "and", guard, b.eval(test))
}

func (w *state) either(a, b *graph.Value, at syntax.Node) *graph.Value {
	if a == nil {
		return b
	}
	return w.expression(at, "or", a, b)
}

// shortCircuit evaluates the right operand only when the left one requires it.
func (w operators) shortCircuit(op syntax.Operator, at syntax.Node, left *graph.Value, right func() *graph.Value, sides ...syntax.Node) *graph.Value {
	base, result := w.fork(), w.temporary()
	defer w.now.turnedBefore()()
	guard := left
	if op == syntax.OpCoalesce {
		guard = w.expression(at, nonnull, left)
	}
	yes, no := w.split(guard)
	short, long := no, yes
	if op != syntax.OpAnd {
		short, long = yes, no
	}
	w.now = short
	w.set(result, left)
	short, w.now = w.now, long
	if op == syntax.OpAnd {
		w.controls = append(w.controls, guard)
	}
	var value *graph.Value
	w.sometimes(func() { value = right() })
	if op == syntax.OpAnd {
		w.controls = w.controls[:len(w.controls)-1]
	}
	w.set(result, value)
	onlyShort := short.live() && !w.now.live()
	w.now = w.join(base, short, w.now)
	if value == nil {
		// A throwing right operand leaves a value only on paths that skipped it.
		if onlyShort {
			return left
		}
		return nil
	}
	resultValue := w.expression(at, symbol(op), left, value)
	if len(sides) > 0 && composed(resultValue) {
		w.recordSides(resultValue, sides)
	}
	return resultValue
}
