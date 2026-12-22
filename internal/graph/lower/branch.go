package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// branch evaluates a choice between arms. As an expression it has the value of
// the arm that is taken.
func (w *walker) branch(n syntax.Node) *graph.Value {
	base, result := w.fork(), w.temporary()
	var subject *graph.Value
	if s := n.One(syntax.PartSubject); s.Valid() {
		subject = w.eval(s)
	}
	arms := w.arms(n, subject, base, result)
	if n.Has(syntax.IsBreakable) || n.Label() != "" {
		to := &target{node: n, frame: w.frame, breaks: n.Has(syntax.IsBreakable)}
		w.targets = append(w.targets, to)
		out := w.exits(arms)
		w.targets = w.targets[:len(w.targets)-1]
		w.take(base, out, func(l *leaving) bool { return l.to == to })
	} else {
		arms()
	}
	return w.now.env.get(result)
}

// fork starts a region whose end joins several flows, and returns the values
// that all of them start from.
func (w *walker) fork() *env {
	base := w.now.env
	w.now.env = base.push()
	return base
}

func (w *walker) arms(n syntax.Node, subject *graph.Value, base *env, result *slot) func() {
	arms := n.All(syntax.PartArms)
	if n.Attr(syntax.AttrOrder) == "any" || n.Attr(syntax.AttrDecided) == "build" {
		return func() { w.anyArm(n, arms, base, result) }
	}
	return func() { w.firstArm(n, arms, subject, base, result) }
}

// firstArm tries the arms in order. The default is tried last wherever it is
// written, and an arm that falls continues in the one written after it.
func (w *walker) firstArm(n syntax.Node, arms []syntax.Node, subject *graph.Value, base *env, result *slot) {
	entered := make([]flow, len(arms))
	guards := make([]*graph.Value, len(arms))
	last := -1
	for i, arm := range arms {
		if !arm.One(syntax.PartTest).Valid() && len(arm.All(syntax.PartPatterns)) == 0 {
			last = i
			continue
		}
		guards[i] = w.condition(arm, subject)
		entered[i], w.now = w.split(guards[i])
	}
	var ended []flow
	if last >= 0 {
		entered[last] = w.now
	} else {
		w.in("branch", n, true, func() {})
		ended = append(ended, w.now)
	}
	var falling flow
	for i, arm := range arms {
		w.now = entered[i]
		if falling.live() {
			w.now = w.join(base, w.now, falling)
			falling = flow{}
		}
		if c := w.arm(arm, guards[i], subject, result); c != nil {
			w.recordOnOthers(c, entered[i+1:], ended)
		}
		if arm.Has(syntax.IsFalls) {
			falling = w.now
		} else {
			ended = append(ended, w.now)
		}
	}
	w.now = w.join(base, append(ended, falling)...)
}

// recordOnOthers records the check that a failing arm states on the paths that
// do not take the arm.
func (w *walker) recordOnOthers(c *graph.Check, groups ...[]flow) {
	for _, flows := range groups {
		for i := range flows {
			for j := range flows[i].paths {
				w.recordOn(&flows[i].paths[j], c)
			}
		}
	}
}

// anyArm is a choice that the source does not decide. Every arm may be taken,
// and with a decision of the build perhaps none.
func (w *walker) anyArm(n syntax.Node, arms []syntax.Node, base *env, result *slot) {
	start := w.now
	covered := slices.ContainsFunc(arms, func(a syntax.Node) bool { return !a.One(syntax.PartTest).Valid() })
	var ended []flow
	if n.Attr(syntax.AttrDecided) != "build" {
		covered = true
	}
	for _, arm := range arms {
		which, known := w.built(n, arm)
		if known && !which {
			continue
		}
		w.now = flow{start.paths, start.env.push()}
		if !known {
			w.now.paths = slices.Clone(start.paths)
			for i := range w.now.paths {
				w.now.paths[i].unknown = w.now.paths[i].unknown || n.Attr(syntax.AttrDecided) == "build"
			}
		}
		w.arm(arm, nil, nil, result)
		ended = append(ended, w.now)
		if known {
			covered = true
			break
		}
	}
	if !covered {
		ended = append(ended, start)
	}
	w.now = w.join(base, ended...)
}

// built says whether the build is known to keep an arm.
func (w *walker) built(n, arm syntax.Node) (is, known bool) {
	if n.Attr(syntax.AttrDecided) != "build" {
		return false, false
	}
	test := arm.One(syntax.PartTest)
	if !test.Valid() {
		return false, false
	}
	if test.Kind() == syntax.Name {
		is, known = w.rules.BuildNames[test.Name()]
		return is, known
	}
	if c, ok := w.Constant(test); ok {
		return truthOf(c.Literal, w.rules.ValueFalsy)
	}
	return false, false
}

// arm runs one arm. If all it does is fail the test, it returns the check of
// the condition that avoids it.
func (w *walker) arm(arm syntax.Node, guard, subject *graph.Value, result *slot) *graph.Check {
	if guard != nil {
		w.controls = append(w.controls, guard)
		defer func() { w.controls = w.controls[:len(w.controls)-1] }()
	}
	before, from := len(w.test.Checks), len(w.out)
	reached := w.now.live()
	had := w.allFailed()
	w.in("branch", arm, true, func() {
		for _, p := range arm.All(syntax.PartPatterns) {
			w.bind(p, subject)
		}
		w.set(result, w.eval(arm.One(syntax.PartBody)))
	})
	if guard == nil || !reached || len(w.test.Checks) != before {
		return nil
	}
	return w.assertion(arm, guard, from, !had && w.allFailed())
}

// allFailed says that every path has recorded a failure and goes on.
func (w *walker) allFailed() bool {
	return w.now.live() && !slices.ContainsFunc(w.now.paths, func(p path) bool { return !p.failed })
}

// condition is the value that decides whether an arm is taken.
func (w *walker) condition(arm syntax.Node, subject *graph.Value) *graph.Value {
	var guard *graph.Value
	for _, p := range arm.All(syntax.PartPatterns) {
		guard = w.either(guard, w.matches(p, subject), p)
	}
	test := arm.One(syntax.PartTest)
	if !test.Valid() {
		return guard
	}
	if guard == nil {
		return w.eval(test)
	}
	for _, p := range arm.All(syntax.PartPatterns) {
		w.bind(p, subject)
	}
	return w.expression(arm, "and", guard, w.eval(test))
}

func (w *walker) either(a, b *graph.Value, at syntax.Node) *graph.Value {
	if a == nil {
		return b
	}
	return w.expression(at, "or", a, b)
}

// shortCircuit evaluates the right operand only when the left one requires it.
func (w *walker) shortCircuit(op syntax.Operator, at syntax.Node, left *graph.Value, right func() *graph.Value) *graph.Value {
	base, result := w.fork(), w.temporary()
	guard := left
	if op == syntax.OpCoalesce {
		guard = w.expression(at, "!=", left, w.null(at))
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
	w.now = w.join(base, short, w.now)
	if value == nil {
		return left
	}
	return w.expression(at, symbol(op), left, value)
}

// sometimes runs code that not every path of the region reaches.
func (w *walker) sometimes(run func()) {
	before := w.conditional
	w.conditional = true
	run()
	w.conditional = before
}
