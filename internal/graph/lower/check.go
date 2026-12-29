package lower

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// check records a check, and the way the code goes on when it fails.
func (r *reading) check(s checks.Step, subject *graph.Value, operands []*graph.Value, source syntax.Node) *graph.Value {
	if fn := r.frame.function; fn.Valid() && s.Row.Failure == "throw" {
		switch r.runtimeAssertion(fn) {
		case perhaps:
			r.unknown(unknown{at: s.At, reason: sharedAssertion, extent: graph.ConstructExtent, reach: append(slices.Clone(operands), subject), mayCheck: true})
			fallthrough
		case yes:
			r.runtimeAssert(s, subject, operands)
			return nil
		}
	}
	if s.Row.Each {
		return r.every(s, subject, operands)
	}
	if parts := r.partsOf(s, subject); len(parts) > 1 {
		return r.each(s, parts)
	}
	c := r.statedCheck(s.At, source, string(s.Kind))
	orig := s
	subject = readTypeTag(c, &s, subject, operands)
	c.Fatal = failing(s.Row)
	c.Message = r.message(s)
	r.states(c, s, subject, operands, false)
	if c.Kind == "type" && c.Variant == "" && c.Accepts == graph.PendingDomain && !r.replaced &&
		subject != nil && subject.Kind == "pending" && !subject.Unknown && !subject.Mutated && !subject.Killed {
		if o := r.about[subject].later; o != nil && o.eager {
			c.Variant = "handle"
		}
	}
	known := c.Kind != "condition"
	condition := r.conditionFor(s, subject, operands)
	_, fixed := r.isTruth(s, operands)
	of, held := r.verdict(condition)
	switch {
	case !known:
		condition = nil
		recordRelation(c, orig, false)
	case fixed && decides(subject):
		r.compared(c, condition)
		recordRelation(c, orig, false)
	case s.Kind != frameworks.Truthy && s.Kind != frameworks.Falsy:
		recordRelation(c, orig, false)
	case of != nil && len(of.checks) == 0:
		c.Comparison = condition
		r.states(c, of.step, of.subject, of.operands, !held)
		recordRelation(c, of.step, !held)
		if of.op != nil {
			of.op.VerdictChecks = append(of.op.VerdictChecks, c)
		}
	default:
		r.compared(c, condition)
		recordRelation(c, orig, false)
	}
	r.lastCheck = verdictCheck{check: c, condition: condition}
	r.decide(s, c, condition)
	if c.Fatal && (unresolvedPattern(s) || of != nil && unresolvedPattern(of.step)) {
		r.unknown(unknown{at: s.At, reason: "whether the expected pattern matches", extent: graph.ConstructExtent, jumps: true})
	}
	return c.Caught
}

// conditionFor derives the boolean condition tested by a check step.
func (r *reading) conditionFor(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	condition := subject
	if s.Kind == frameworks.Falsy && subject != nil {
		condition = r.expression(s.At, "!", subject)
	}
	is, fixed := r.isTruth(s, operands)
	switch {
	case fixed && decides(subject):
		if condition = subject; !is {
			condition = r.expression(s.At, "!", subject)
		}
	case s.Kind != frameworks.Truthy && s.Kind != frameworks.Falsy:
		condition = r.asExpression(s, subject, operands)
	}
	return condition
}

// partition splits live paths by whether condition is proved true, proved
// false, or unknown.
func (r *reading) partition(condition *graph.Value) (passed, failed, open flow) {
	passed = flow{env: r.now.env}
	failed = flow{env: r.now.env.push()}
	open = flow{env: r.now.env.push()}
	if condition == nil {
		open.paths = r.now.paths
		return passed, failed, open
	}
	for _, p := range r.now.paths {
		if is, known := r.truth(&p, condition); !known {
			open.paths = append(open.paths, p)
		} else if is {
			passed.paths = append(passed.paths, p)
		} else {
			failed.paths = append(failed.paths, p)
		}
	}
	return passed, failed, open
}

// runtimeAssert preserves the throw and control effects of a throwing
// assertion without crediting it as a test-authored check.
// Proved-true paths continue without throwing; proved-false paths leave by
// throw; only unknown paths may throw.
func (r *reading) runtimeAssert(s checks.Step, subject *graph.Value, operands []*graph.Value) {
	passed, failed, open := r.partition(r.conditionFor(s, subject, operands))
	base := r.now.env
	var live []flow
	if passed.live() {
		passed.env = base.push()
		live = append(live, passed)
	}
	if failed.live() {
		r.now = failed
		r.sometimesIf(passed.live() || open.live(), func() {
			r.runMessage(s)
			if r.now.live() {
				r.leave(leaving{by: byThrow, failure: raised(s.Row.Throws)}, s.At)
			}
		})
		live = append(live, r.now)
	}
	if open.live() {
		r.now = open
		r.mayFail(s, nil)
		live = append(live, r.now)
	}
	if len(live) == 0 {
		r.now = flow{env: base.push()}
		return
	}
	r.now = r.join(base, live...)
}

func dynamicMessage(o checks.Operand) bool {
	return o.Role == frameworks.AsMessage && o.Node.Valid() && o.Node.Kind() != syntax.Literal
}

// A failure branch has its own environment. A value cached on another
// branch, including another conjunct's failure, cannot be replayed here.
func (r *reading) runMessage(s checks.Step) {
	if s.Row.MessageOnFailure {
		for _, o := range s.Operands {
			if dynamicMessage(o) && r.now.live() {
				r.eval(o.Node)
			}
		}
	}
}

// partsOf gives the conditions that a check of a truth asks for.
func (r *reading) partsOf(s checks.Step, subject *graph.Value) []conjunct {
	if s.Kind != frameworks.Truthy && s.Kind != frameworks.Falsy || s.Negated || len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		return nil
	}
	return r.conjuncts(s.At, subject, s.Kind == frameworks.Truthy)
}

// each makes a check of each condition that must hold, as if one stood after the
// other. For non-fatal checks, paths where an earlier conjunct does not hold
// short-circuit and bypass later conjuncts.
func (r *reading) each(s checks.Step, parts []conjunct) *graph.Value {
	s.Kind, s.Subject.Node = frameworks.Truthy, syntax.Node{}
	base := r.fork()
	var bypassed []flow
	for i, p := range parts {
		if !r.now.live() {
			break
		}
		from := len(r.test.Checks)
		r.check(s, p.holds, nil, p.source)
		p.places(r.test.Checks[from], s.At, r.state)
		r.parts[s.At] = append(r.parts[s.At], verdictCheck{check: r.test.Checks[from], condition: p.holds, failed: r.lastCheck.failed})
		if !failing(s.Row) && i+1 < len(parts) && r.now.live() {
			yes, no := r.split(p.holds)
			if no.live() {
				bypassed = append(bypassed, no)
			}
			r.now = yes
		}
	}
	if len(bypassed) > 0 {
		r.now = r.join(base, append(bypassed, r.now)...)
	}
	return nil
}

// every makes a check of each element. Without an element nothing is checked.
func (r *reading) every(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	row := *s.Row
	row.Each = false
	s.Row = &row
	base := r.fork()
	l := &looping{r.walker, s.At, &graph.Loop{Span: spanOf(s.At)}, &target{node: s.At, frame: r.frame}}
	r.test.Loops = append(r.test.Loops, l.facts)
	ended := l.repeat(subject, func() { r.check(s, l.facts.Element, operands, stated(s.At)) })
	r.now = r.join(base, ended, l.now)
	return nil
}

// isTruth says that a check asks for exactly true or exactly false.
func (r *reading) isTruth(s checks.Step, operands []*graph.Value) (is, ok bool) {
	if s.Kind != frameworks.Identity && s.Kind != frameworks.Equal || s.Negated || s.Subject.View != "" || len(operands) != 1 {
		return false, false
	}
	l := r.about[operands[0]].literal
	if l == nil || !l.Complete || l.Form != "bool" {
		return false, false
	}
	return l.Value == "true", true
}

// decides says that a value is always true or false, as a comparison is.
func decides(v *graph.Value) bool {
	if v == nil || v.Kind != expressionKind {
		return false
	}
	_, ok := comparisons[v.Name]
	return ok || v.Name == "!" || v.Name == symbol(syntax.OpIn) || v.Name == symbol(syntax.OpNotIn)
}

// asExpression is the condition under which a check with two operands holds.
func (r *reading) asExpression(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	if subject == nil || len(operands) != 1 || s.Negated || s.Subject.View != "" {
		return nil
	}
	if _, same := r.sameValue(s, subject, operands); same {
		return r.literal(s.At, syntax.LiteralValue{Form: "bool", Value: strconv.FormatBool(s.Kind == frameworks.Identity), Complete: true})
	}
	if r.differentNumericTypes(s, subject, operands) {
		return r.literal(s.At, syntax.LiteralValue{Form: "bool", Value: strconv.FormatBool(s.Kind == frameworks.NotEqual), Complete: true})
	}
	// Two values that differ are not equal either where the types count too.
	strict := s.Kind == frameworks.Equal && !slices.ContainsFunc(s.Compares, func(c frameworks.Comparison) bool { return c != "deep" && c != "same_type" })
	if len(s.Compares) > 0 && !strict {
		return nil
	}
	for name, kinds := range comparisons {
		if kinds[0] == s.Kind {
			v := &graph.Value{Kind: expressionKind, Name: name, Args: []*graph.Value{subject, operands[0]}}
			return v
		}
	}
	return nil
}

// decide records the check on the paths where it can hold. On a path where it
// cannot, or where something looks at its failure, the code leaves.
func (r *reading) decide(s checks.Step, c *graph.Check, condition *graph.Value) {
	r.record(c)
	if condition != nil {
		passed, fails, open := r.partition(condition)
		holds := flow{env: r.now.env, paths: slices.Concat(passed.paths, open.paths)}
		if fails.live() {
			base := r.now.env
			r.now = fails
			if s.Row.Failure == "record" {
				r.sometimesIf(holds.live(), func() { r.lastCheck.failed = r.recordFailure(spanOf(s.At), c) })
			} else {
				r.sometimesIf(holds.live(), func() {
					r.runMessage(s)
					if r.now.live() {
						r.fail(s.At, s.Row, c)
					}
				})
			}
			holds.env = holds.env.push()
			r.now = r.join(base, holds, r.now)
		}
		// A written constant cannot have another outcome. Other checks may
		// pass only because of the current implementation under test.
		if c.Kind == "constant" && (c.Variant == "always_true" || !open.live()) {
			return
		}
		if !open.live() && (r.writtenComparison(c.Span, condition) || slices.Contains(s.Compares, "same_value") && r.about[condition].literal != nil) {
			return
		}
	}
	if failing(s.Row) && r.now.live() {
		r.mayFail(s, c)
	}
}

func (r *reading) writtenComparison(at graph.Span, condition *graph.Value) bool {
	if !decides(condition) || len(condition.Args) != 2 {
		return false
	}
	for _, operand := range condition.Args {
		if !r.about[operand].written || !encloses(at, operand.Span) {
			return false
		}
	}
	return true
}

// mayFail notes that a check can end the code around it.
func (r *reading) mayFail(s checks.Step, c *graph.Check) {
	l := leaving{by: byThrow, failure: raised(s.Row.Throws)}
	switch s.Row.Failure {
	case "end_function":
		l.by, l.to, l.settled = byFailure, r.frame.target, true
	case "end_process":
		l.by = byEnd
	case "end_test":
		l.by, l.settled = byFailure, true
	}
	if !r.now.live() || !s.Row.MessageOnFailure || !slices.ContainsFunc(s.Operands, dynamicMessage) {
		r.mayLeave(l, s.At, c)
		return
	}
	// Even when the failure path ends here, a message can read a binding.
	// Do not run the expression or carry its effects into normal execution.
	if r.watched == 0 {
		for _, o := range s.Operands {
			if dynamicMessage(o) {
				for _, b := range r.Touches(o.Node).Reads {
					r.noteRead(r.now.env.get(r.slotOf(b)))
				}
			}
		}
		return
	}
	// A handler can observe the argument effects. The normal path cannot.
	normal := r.now
	r.fork()
	r.now.paths = slices.Clone(normal.paths)
	r.sometimes(func() {
		r.runMessage(s)
		r.mayLeave(l, s.At, c)
	})
	normal.env = normal.env.push()
	r.now = normal
}

// assertion reads an arm that only fails the test as checks of the conditions
// that avoid it. from is where the exits of the arm start.
func (w *state) assertion(arm syntax.Node, guard *graph.Value, from int, recorded bool) []*graph.Check {
	if !recorded && (w.now.live() || from == len(w.out)) {
		return nil
	}
	var transferred, ended bool
	for _, l := range w.out[from:] {
		if l.exit.Implicit {
			continue
		}
		switch l.by {
		case byReturn, byBreak, byContinue:
			if !l.flow.allFailed(w.level) {
				return nil
			}
			transferred = true
		default:
			if l.kind() != byFailure && (l.by != byThrow || w.watched > 0) {
				return nil
			}
			ended = true
		}
	}
	if transferred && ended {
		return nil
	}
	fatal := !recorded && !transferred
	if fn := w.frame.function; fatal && fn.Valid() && w.production(fn) && !slices.ContainsFunc(w.out[from:], func(l leaving) bool { return l.by == byFailure }) {
		return nil // production code that throws states nothing about the test
	}
	if slices.ContainsFunc(w.out[from:], func(l leaving) bool { return l.rethrow }) {
		return nil // conditional rethrow of caught failure is an exit path, not a check
	}
	// A recorded failure followed by a transfer still reaches its target.
	discard := !transferred && w.watched == 0 && !(w.inChild && slices.ContainsFunc(w.out[from:], interruptsParent))
	of, held := w.verdict(guard)
	if of != nil && len(of.checks) > 0 && !held {
		// The check has failed on every path that comes here.
		for _, c := range of.checks {
			c.check.Fatal = c.check.Fatal || fatal
		}
		if discard {
			w.out, w.now = w.out[:from], flow{env: w.now.env.push()}
		}
		return nil
	}
	var made []*graph.Check
	parts := w.conjuncts(arm, guard, false)
	for _, p := range parts {
		c := w.statedCheck(arm, p.source, string(frameworks.Falsy), guard)
		c.Controls = slices.DeleteFunc(c.Controls, func(v *graph.Value) bool { return v == guard })
		c.Fatal = fatal
		if of, held := w.verdict(p.holds); of != nil && len(of.checks) == 0 {
			c.Comparison = p.written
			w.states(c, of.step, of.subject, of.operands, !held)
			recordRelation(c, of.step, !held)
			if of.op != nil {
				of.op.VerdictChecks = append(of.op.VerdictChecks, c)
			}
		} else {
			w.compared(c, p.holds)
		}
		if len(parts) > 1 {
			p.places(c, arm, *w)
		}
		made = append(made, c)
	}
	if discard && len(w.handling) == 0 {
		// The failure of a check is not a path of its own, unless something
		// looks at it or it occurs inside an exception handler.
		w.out = w.out[:from]
		w.now = flow{env: w.now.env.push()}
	}
	return made
}
