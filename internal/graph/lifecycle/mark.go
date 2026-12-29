package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// answer is a condition as far as the source settles it.
type answer uint8

const (
	unsettled answer = iota
	yes
	no
)

// mark is what the source says about whether a test runs. The zero value says
// that nothing stops it.
type mark struct {
	never, unsure bool
	when          []Condition
	focus         []*focus // outermost first
	lenient       *mark
	expects       []role
	settles       bool                 // the runner waits for what the test returns
	maySettle     bool                 // it is not known whether it does
	assumed       []resolve.Assumption // what this relies on
}

// focus is a mark that keeps the tests outside it from running.
type focus struct {
	unsure bool
	inner  bool // it holds another focus, which narrows it
}

func mergeAssumed(a, b []resolve.Assumption) []resolve.Assumption {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make([]resolve.Assumption, 0, len(a)+len(b))
	for _, src := range [][]resolve.Assumption{a, b} {
		for _, x := range src {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out
}

func (m mark) and(o mark) mark {
	m.never = m.never || o.never
	m.unsure = m.unsure || o.unsure
	m.settles = m.settles || o.settles
	m.maySettle = m.maySettle || o.maySettle
	m.assumed = mergeAssumed(m.assumed, o.assumed)
	m.when = slices.Concat(m.when, o.when)
	m.expects = slices.Concat(m.expects, o.expects)
	if len(o.focus) > 0 {
		for _, f := range m.focus {
			f.inner = true
		}
		m.focus = slices.Concat(m.focus, o.focus)
	}
	m.lenient = addLenient(m.lenient, o.lenient)
	return m
}

// addLenient combines two marks' lenience in additive composition (such as
// appending to a mark list or stacking annotations). An inactive mark (never)
// does not erase a prior active, conditional, or uncertain mark, and preserves
// conditions and assumptions when paired with a single active/conditional mark.
func addLenient(prev, next *mark) *mark {
	if next == nil {
		return prev
	}
	if prev == nil {
		return next
	}
	assumed := mergeAssumed(prev.assumed, next.assumed)
	if prev.never && next.never {
		return &mark{never: true, assumed: assumed}
	}
	if next.never {
		out := *prev
		out.assumed = assumed
		return &out
	}
	if prev.never {
		out := *next
		out.assumed = assumed
		return &out
	}
	if (!prev.unsure && len(prev.when) == 0) || (!next.unsure && len(next.when) == 0) {
		return &mark{assumed: assumed}
	}
	return &mark{unsure: true, assumed: assumed}
}

func (m mark) verdict() Verdict {
	if m.never {
		return Verdict{Never: true}
	}
	return Verdict{Runs: !m.unsure && len(m.when) == 0, When: m.when}
}

// narrowed applies the focus marks of the file to one test.
func (e *engine) narrowed(m mark) mark {
	if len(m.focus) > 0 && !m.focus[len(m.focus)-1].inner || len(e.focused) == 0 {
		return m
	}
	if slices.ContainsFunc(e.focused, func(f *focus) bool { return !f.unsure }) {
		m.never = true
	} else {
		m.unsure = true
	}
	return m
}

// under adds a condition to a mark.
func (e *reader) under(m mark, at syntax.Node, is bool) mark {
	var holds answer
	c := Condition{At: at, Is: is}
	if c.Build() {
		holds = built(at, resolve.WithTests)
	} else {
		m.assumed = mergeAssumed(m.assumed, e.gather(func() { holds = e.truth(at) }))
	}
	switch holds {
	case unsettled:
		m.when = append(slices.Clip(m.when), c)
	case yes:
		m.never = m.never || !is
	case no:
		m.never = m.never || is
	}
	return m
}

// markOf reads what a role says about running the test it is on.
func (e *engine) markOf(r role) mark {
	m := mark{settles: Result(r.row.Result) == ResultSettles, maySettle: r.unknownField("result")}
	for _, how := range r.row.Modifies {
		switch how {
		case "skip":
			m = m.and(e.applies(r, false))
		case "lenient":
			lenient := e.applies(r, true)
			m.lenient = &lenient
		case "focus":
			f := &focus{unsure: r.row.SkipWhen == "unknown" || r.unknownField("skip_when")}
			e.focused = append(e.focused, f)
			m.focus = append(m.focus, f)
		case "must_fail":
			if r.row.SkipWhen == "" && !r.unknownField("skip_when") {
				m.expects = append(m.expects, r)
				continue
			}
			lenient := e.applies(r, true) // it must fail only at times
			m.lenient = &lenient
		}
	}
	m.unsure = m.unsure || r.unknownField("modifies")
	return m
}

// applies says when the test may run beside a mark. For a mark that does not
// stop the test, holds asks instead when the mark itself applies.
func (e *reader) applies(r role, holds bool) mark {
	at, _ := e.first(r.at, r.row.Takes, r.row.Condition)
	switch {
	case r.unknownField("skip_when") || r.unknownField("condition") || r.row.SkipWhen == "unknown":
		return mark{unsure: true}
	case r.row.SkipWhen == "":
		return mark{never: !holds}
	case !at.Valid():
		return mark{unsure: true}
	case at.Kind() == syntax.Literal && at.Literal().Form != "bool":
		return mark{unsure: true} // the framework evaluates it in its own way
	}
	return e.under(mark{}, at, (r.row.SkipWhen == "true") == holds)
}

// reached is one arm of a branch with what must hold to take it.
type reached struct {
	node syntax.Node
	mark mark
}

// arms says when each arm of a branch is taken.
func (e *reader) arms(branch syntax.Node, m mark) []reached {
	var out []reached
	subject := branch.One(syntax.PartSubject).Valid()
	for _, arm := range branch.All(syntax.PartArms) {
		if arm.Kind() != syntax.Arm {
			continue
		}
		here, test := m, arm.One(syntax.PartTest)
		switch {
		case subject || len(arm.All(syntax.PartPatterns)) > 0:
			here.unsure = true
		case test.Valid():
			here = e.under(m, test, true)
			m = e.under(m, test, false)
		}
		out = append(out, reached{arm, here})
	}
	return out
}

// truth evaluates a runtime condition.
func (e *reader) truth(n syntax.Node) answer {
	switch n.Kind() {
	case syntax.Literal:
		return boolean(n.Literal())
	case syntax.OperatorNode:
		return e.combined(n)
	}
	if c, ok := e.Constant(n); ok {
		return boolean(c.Literal)
	}
	return unsettled
}

// combined evaluates an operator from what truth says of its operands.
func (e *reader) combined(n syntax.Node) answer {
	ops, operands := n.Ops(), n.All(syntax.PartOperands)
	if len(ops) == 0 {
		return unsettled
	}
	var stops answer // the operand value that settles the whole
	switch ops[0] {
	case syntax.OpNot:
		return e.truth(operands[0]).not()
	case syntax.OpAnd:
		stops = no
	case syntax.OpOr:
		stops = yes
	default:
		return unsettled
	}
	out := stops.not()
	for _, o := range operands {
		switch e.truth(o) {
		case stops:
			return stops
		case unsettled:
			out = unsettled
		}
	}
	return out
}

func (a answer) not() answer {
	switch a {
	case yes:
		return no
	case no:
		return yes
	}
	return unsettled
}

func settled(v bool) answer {
	if v {
		return yes
	}
	return no
}

func boolean(v syntax.LiteralValue) answer {
	if v.Form != "bool" || !v.Complete {
		return unsettled
	}
	return settled(v.Value == "true")
}
