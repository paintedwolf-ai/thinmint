package lower

import (
	"math"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// reading does what the tables say of one call or chain. Each node of it is
// evaluated once.
type reading struct {
	*walker
	values    map[syntax.Node]*graph.Value
	parts     map[syntax.Node][]verdictCheck // of a check that states several things
	lastCheck verdictCheck                   // last single check recorded by check()
	result    *graph.Value                   // of the function that the row runs
	unsure    bool                           // a link before did something that is not followed
}

func (w *walker) reading() *reading {
	return &reading{walker: w, values: map[syntax.Node]*graph.Value{}, parts: map[syntax.Node][]verdictCheck{}}
}

// steps does each step in the order of evaluation.
func (r *reading) steps(n syntax.Node, e checks.Expression) *graph.Value {
	made := make([]*graph.Value, len(e.Steps))
	for i, s := range e.Steps {
		if r.unsure {
			s.Unknown = append(slices.Clone(s.Unknown), "chain")
		}
		made[i] = r.step(s)
		if s.At != n && (made[i] != nil || i+1 < len(e.Steps) && e.Steps[i+1].Row.OpenCompletion) {
			r.values[s.At] = made[i]
		}
	}
	if len(e.Gaps) > 0 {
		c := call{walker: r.walker, at: n}
		if len(e.Steps) == 0 {
			c = r.prepare(n)
		}
		return r.brokenChain(c, e)
	}
	if len(e.Steps) == 0 {
		return nil
	}
	s := e.Steps[e.Value.Step]
	if e.Value.Is == "nothing" && (s.Row.Returns == "nothing" || !valued(s.Row)) {
		return nil
	}
	if v := made[e.Value.Step]; v != nil && (r.about[v].double != nil || r.about[v].answers) {
		if known := r.about[v]; started(e.Value.Chain) {
			known.chain = e.Value.Chain
			r.about[v] = known
		}
		return v
	}
	if started(e.Value.Chain) {
		v := r.made(n, "chain")
		r.about[v] = about{chain: e.Value.Chain, subject: r.values[s.Subject.Node]}
		return v
	}
	if e.Value.Is == "subject" || e.Value.Is == "matched" {
		return r.values[s.Subject.Node]
	}
	if e.Value.Is == "result" {
		return r.result
	}
	if e.Value.Is == "passed" && s.Row.Effect == "check" {
		return r.passed(n, s)
	}
	return made[e.Value.Step]
}

// valued says that a call has a value even if its row says nothing of it. What
// checks the test, ends it or writes something has none.
func valued(r *frameworks.CheckRow) bool {
	return !slices.Contains([]string{"check", "step", "verify", "failure", "skip", "output"}, r.Effect)
}

// brokenChain is a chain with a link that has no row. What came before holds.
// The link and those after it may check the subject.
func (r *reading) brokenChain(c call, e checks.Expression) *graph.Value {
	var reach []*graph.Value
	if len(e.Steps) == 0 {
		if c.subtest() || c.registers() {
			return r.made(c.at, "id")
		}
	} else {
		for _, s := range e.Steps {
			reach = append(reach, r.values[s.Subject.Node])
		}
		for _, a := range c.at.All(syntax.PartArguments) {
			c.arguments = append(c.arguments, argument{value: r.valueOf(a.One(syntax.PartValue))})
		}
	}
	v := c.operation()
	v.Origin.Unknown = true
	if on := r.heldBy(c.at); on != nil && on.DoubleAutoMembers {
		r.perhapsAnother(v)
	}
	r.unknown(unknown{reason: "a link without a meaning", at: e.Gaps[0].At, extent: graph.CallExtent, call: v.Origin, reach: append(reach, c.values()...), mayCheck: true, mayExit: true, replaces: true})
	return v
}

// valueOf evaluates a node of a call once.
func (r *reading) valueOf(n syntax.Node) *graph.Value {
	if !n.Valid() {
		return nil
	}
	v, ok := r.values[n]
	if !ok {
		v = r.eval(n)
		if of := r.about[v]; of.subject != nil {
			r.unsure = r.unsure || of.chain.Settles != ""
			v = of.subject // the value is a chain that was started before
		}
		r.values[n] = v
	}
	return v
}

// evalGaps evaluates argument expressions that no operand claimed so their
// evaluation side effects are preserved independently of row uncertainty.
func (r *reading) evalGaps(s checks.Step) {
	for _, g := range s.Gaps {
		switch {
		case g.At == s.At: // what is missing has the place of the call
		case within(s.At, g.At): // a later link, whose value is that of the chain read here
			for _, a := range g.At.All(syntax.PartArguments) {
				r.valueOf(a.One(syntax.PartValue))
			}
		default:
			r.valueOf(g.At)
		}
	}
}

func (r *reading) step(s checks.Step) *graph.Value {
	if s.Row.Evaluated == "compile" {
		// Value arguments still run. Type arguments and the check itself do not.
		for _, a := range s.At.All(syntax.PartArguments) {
			r.valueOf(a.One(syntax.PartValue))
		}
		if s.Row.Effect == "check" {
			r.test.CompileCheck(spanOf(s.At))
		}
		return nil
	}
	if s.Negated && s.Row.Negated == "unsupported" {
		// Arguments are evaluated, but the matcher rejects the combination
		// before it calls its subject.
		r.valueOf(s.Subject.Node)
		r.operands(s.At, &s)
		r.now = r.now.uncertainContinuation()
		r.unknown(unknown{at: s.At, extent: graph.CallExtent, reason: "unsupported matcher negation", mayCheck: true, mayExit: true})
		return nil
	}
	if s.Subject.Use != "" && s.Subject.Use != "value" || s.Row.Effect == "protects" {
		parent := s.At.Parent().Kind()
		exposesResult := parent != syntax.Block && parent != syntax.Resource
		v := r.extent(s, exposesResult, func() { r.result = r.subject(s.Subject) })
		if !r.now.live() {
			return nil
		}
		if !s.Row.OpenCompletion && open(s) {
			return r.opened(s, r.result, nil)
		}
		return v
	}
	var subject *graph.Value
	if s.Subject.Called {
		subject = r.subject(s.Subject)
	} else {
		subject = r.valueOf(s.Subject.Node)
	}
	operands := r.operands(s.At, &s)
	r.evalGaps(s)
	if s.Row.Clears {
		if on := r.receiver(s.At); on != nil {
			if r.standing.cleared == nil {
				r.standing.cleared = make(map[*graph.Value]boundary)
			}
			at := boundary{r.test, len(r.test.Operations)}
			targets, transient := (stage{&r.state}).affected(on)
			if !transient {
				r.standing.cleared[on] = at
			}
			for _, d := range targets {
				r.standing.cleared[d.value] = at
			}
		}
	}
	if ofDouble(s) {
		return doubles{r}.step(s, operands)
	}
	if s.Kind == frameworks.Interaction {
		s, subject, operands = r.received(s, subject)
	}
	if subject != nil && s.Subject.View == "size" {
		subject = r.sizeProjection(s.At, subject)
	}
	switch h := r.handled(s); {
	case h == no:
		return r.effect(s, subject, operands)
	case h == perhaps:
		v := r.effect(s, subject, operands)
		v.Origin.Unknown = true
		r.unknown(unknown{reason: "a check through a value that may be another test", at: s.At, extent: graph.CallExtent, call: v.Origin, reach: append(operands, subject), mayCheck: true, mayExit: true})
		return v
	}
	if open(s) {
		return r.opened(s, subject, operands)
	}
	switch s.Row.Effect {
	case "comparison":
		return r.compares(s, subject, operands)
	case "check":
		if s.Row.Evaluated == "verified" {
			r.expects(s, subject, operands)
			return subject
		}
		return r.check(s, subject, operands, stated(s.At))
	case "verify":
		return r.verifies(s, subject)
	case "step":
		if s.Row.Returns == "record" {
			return r.calls(s.At, subject)
		}
		return subject
	case "failure":
		what := raised(s.Row.Throws)
		if len(operands) == 1 && s.Operands[0].Role == frameworks.AsArguments && s.Row.Throws == "" {
			what.value = operands[0]
		}
		r.failWith(what, s.At, s.Row, nil)
		return nil
	case "skip":
		r.skip(s)
		return nil
	}
	return r.effect(s, subject, operands)
}

// operands gives the values that a step compares with. A value that the row
// states is placed at the call.
func (r *reading) operands(at syntax.Node, step *checks.Step) []*graph.Value {
	var out []*graph.Value
	for _, o := range step.Operands {
		if step.Row.MessageOnFailure && dynamicMessage(o) {
			continue
		}
		if o.Matcher != nil {
			for _, s := range o.Matcher.Steps {
				out = append(out, r.operands(at, &s)...)
			}
			continue
		}
		if o.Row.Pattern {
			if a := patternArgument(o); a.Valid() {
				if guard := a.One(syntax.PartTest); guard.Valid() {
					r.unread(guard, "whether the pattern guard runs")
				} else if !a.One(syntax.PartPattern).Valid() {
					r.unread(a, "the pattern in an argument")
				}
			}
			continue
		}
		if o.Role == frameworks.AsCall || o.Role == frameworks.AsHandler {
			continue // it describes a call that is not made, or runs later
		}
		if !o.Node.Valid() && o.Value.Form != "" {
			out = append(out, r.literal(at, syntax.LiteralValue{Form: o.Value.Form, Value: o.Value.Text, Complete: true}))
			continue
		}
		if v := r.valueOf(o.Node); v != nil && o.Role != frameworks.AsMessage && o.Role != frameworks.AsHandle {
			out = append(out, v)
		}
	}
	return out
}

// effect records a call whose row describes something other than a check.
func (r *reading) effect(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	c := call{walker: r.walker, at: s.At}
	for _, v := range append([]*graph.Value{subject}, operands...) {
		if v != nil {
			c.arguments = append(c.arguments, argument{value: v})
		}
	}
	v := c.operation()
	op := v.Origin
	op.Total = harmless(s.Row) && !s.Row.MayFail
	op.Pure = slices.Contains([]string{"ambient", "size", "text", "message", "pure", "quantifier", "none", "nullable", "comparison"}, s.Row.Effect)
	switch s.Row.Effect {
	case "double", "scoped_state":
		op.Setup = true
		v.Double = s.Row.Effect == "double"
	case "resource":
		known := r.about[v]
		known.resource = true
		r.about[v] = known
	case "pure":
		if s.Row.Iterates != "" || slices.Contains(s.Unknown, "iterates") {
			r.iterates(s, v)
		}
	case "quantifier":
		r.quantifies(s, v, subject, operands)
	case "text":
		v.Type = "text"
		if args := s.At.All(syntax.PartArguments); len(args) == 1 && args[0].Label() == "" && args[0].Attr(syntax.AttrSpread) == "" &&
			len(op.Arguments) == 1 && len(s.Gaps) == 0 && !open(s) {
			ab := r.about[v]
			ab.textOf = op.Arguments[0]
			r.about[v] = ab
		}
	case "wildcard":
		v.Wildcard = true
	case "ambient":
		v.Ambient = true
		op.Total = len(r.rules.OperatorUser) == 0 || !slices.ContainsFunc(op.Arguments, func(a *graph.Value) bool { return r.about[a].literal == nil }) // a name of another type fails
	case "recovers":
		r.recover(s.At, v)
	case "size":
		v.Kind, v.Type = "call", "number"
		of := subject
		if of == nil && len(op.Arguments) == 1 {
			of = op.Arguments[0]
		}
		if of != nil {
			v.Cardinality = &graph.CardinalityInputs{Size: of}
		}
	}
	if mayDispatch(s, r) && !r.builtinSequence(v.SizeInput(), false) && !r.builtinSequence(r.about[v].textOf, true) {
		// User methods can write or throw without erasing the input
		// relationship described by a conversion, quantifier or iterator.
		if op.Pure && v.SizeInput() == nil && len(s.Gaps) == 0 && !open(s) {
			op.Outputs = []*graph.Output{{Span: v.Span, Result: v, Inputs: v.Deps}}
		}
		op.Pure, op.Total = false, false
		r.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}, call: op}, s.At, nil)
	}
	if s.Row.ResultType != "" {
		if module, member, ok := strings.Cut(s.Row.ResultType, "."); ok {
			known := r.about[v]
			known.declared = &resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{member}}
			r.about[v] = known
		}
	}
	return v
}

// quantifies says of which elements a condition must hold. A comprehension holds
// both, if it goes through every element of one value.
func (r *reading) quantifies(s checks.Step, v, subject *graph.Value, operands []*graph.Value) {
	v.Type = "bool"
	r.requestElements(subject)
	over, condition := subject, (*graph.Value)(nil)
	switch n := s.Subject.Node; {
	case len(operands) == 1:
		condition = operands[0]
		if fns, complete, _ := r.Functions(s.Operands[0].Node); !complete || slices.ContainsFunc(fns, func(fn syntax.Node) bool { return r.summary(fn).acts != no }) {
			v.Origin.Total, v.Origin.Pure = false, false
			c := call{walker: r.walker, at: s.At}
			r.unknown(unknown{reason: "what a condition on each element does", at: s.At, extent: graph.CallExtent, call: v.Origin, reach: c.reachable(v, append(operands, subject)), mayCheck: true, mayExit: true})
		}
	case n.Valid() && n.Kind() == syntax.Comprehension && len(n.All(syntax.PartClauses)) == 1 && subject != nil && len(subject.Args) == 2:
		over, condition = subject.Args[0], subject.Args[1]
	}
	if over == nil || condition == nil {
		return
	}
	v.Kind, v.Name = "quantifier", s.Row.Holds
	v.Args = []*graph.Value{over, condition}
	if extra := len(v.Args) - len(v.Deps); extra > 0 {
		r.cost.Work += extra
	}
	v.Deps = slices.Clone(v.Args)
}

// iterates says how a value goes through the arguments of the call that made it.
func (r *reading) iterates(s checks.Step, v *graph.Value) {
	if s.Row.Iterates == "numbers" {
		if !slices.ContainsFunc(s.At.All(syntax.PartArguments), func(a syntax.Node) bool { return a.Attr(syntax.AttrSpread) != "" }) {
			if n, ok := r.between(v.Origin.Arguments); ok {
				r.counts(v, n)
			} else if len(v.Origin.Arguments) == 1 {
				r.rangeOf(v, v.Origin.Arguments[0])
			}
		}
		return
	}
	var sources []*graph.Value
	v.IterKind = map[string]graph.IteratorKind{"first": graph.IteratorPreserving, "shortest": graph.IteratorShortest, "equal": graph.IteratorStrictZip}[s.Row.Iterates]
	for _, a := range s.At.All(syntax.PartArguments) {
		if a.Attr(syntax.AttrSpread) != "" || slices.Contains(s.Unknown, "iterates") {
			sources = nil
			break
		}
		if of := r.valueOf(a.One(syntax.PartValue)); of != nil && a.Label() == "" {
			if v.IterKind != graph.IteratorPreserving || len(sources) == 0 {
				sources = append(sources, of)
			}
		}
	}
	if len(sources) == 0 {
		v.IterKind = graph.IteratorUnknown
	} else {
		v.Cardinality = &graph.CardinalityInputs{Sources: sources}
	}
	known := r.about[v]
	known.forwards = len(sources) > 0
	r.about[v] = known
	if least, most := r.walker.size(v); least > 0 || most == 0 || !r.mayBeEmpty(v, map[*graph.Value]bool{}) {
		v.Iterates(least, most)
	}
}

// rangeOf bounds a single-argument range whose bound is a standard size or a
// standard size plus a positive whole constant.
func (r *reading) rangeOf(v, bound *graph.Value) {
	if bound == nil {
		return
	}
	if bound.SizeInput() != nil {
		v.IterKind = graph.IteratorPreserving
		v.Cardinality = &graph.CardinalityInputs{Sources: []*graph.Value{bound.SizeInput()}}
		if least, most := r.walker.size(v); least > 0 || most == 0 || !r.mayBeEmpty(v, map[*graph.Value]bool{}) {
			v.Iterates(least, most)
		}
		return
	}
	if bound.Kind == expressionKind && bound.Name == symbol(syntax.OpAdd) && len(bound.Args) == 2 {
		a, b := bound.Args[0], bound.Args[1]
		if b.SizeInput() != nil {
			a, b = b, a
		}
		if a.SizeInput() != nil {
			if k, ok := r.whole(b); ok && k > 0 {
				l, m := r.walker.size(a.SizeInput())
				if l > math.MaxInt-k || (m >= 0 && m > math.MaxInt-k) {
					return
				}
				most := -1
				if m >= 0 {
					most = m + k
				}
				known := r.about[v]
				known.sized = &extents{l + k, most}
				r.about[v] = known
				v.Iterates(l+k, most)
			}
		}
	}
}

// sizeProjection counts elements, whether requested by a check or read directly.
func (m *maker) sizeProjection(at syntax.Node, of *graph.Value) *graph.Value {
	v := m.derived(at, "call", of)
	if of != nil {
		v.Cardinality = &graph.CardinalityInputs{Size: of}
	}
	v.Type = "number"
	return v
}

// skip ends the test without a verdict where its condition says so. Any value
// that is not fixed leaves both ways.
func (r *reading) skip(s checks.Step) {
	i := slices.IndexFunc(s.Operands, func(o checks.Operand) bool { return o.Role == frameworks.AsCondition })
	if s.Row.SkipWhen == "" {
		r.leave(leaving{by: bySkip, settled: true}, s.At)
		return
	}
	var condition *graph.Value
	if i >= 0 {
		condition = r.valueOf(s.Operands[i].Node)
	}
	if fn := r.about[condition].runs; fn != nil {
		condition = call{walker: r.walker, at: s.At}.enter(fn)
	}
	if condition == nil {
		condition = r.made(s.At, "id")
	}
	if s.Row.SkipWhen == "unknown" {
		condition = r.expression(s.At, "holds", condition)
	}
	base := r.fork()
	skipped, rest := r.split(condition)
	if s.Row.SkipWhen == "false" {
		skipped, rest = rest, skipped
	}
	r.now = skipped
	r.sometimes(func() { r.leave(leaving{by: bySkip, settled: true}, s.At) })
	r.now = r.join(base, rest)
}

// fail does what the failure of a check or of a failing call does.
func (r *reading) fail(at syntax.Node, row *frameworks.CheckRow, check *graph.Check) {
	r.failWith(raised(row.Throws), at, row, check)
}

func (r *reading) failWith(what failure, at syntax.Node, row *frameworks.CheckRow, check *graph.Check) {
	l := leaving{by: byFailure, failure: what}
	switch row.Failure {
	case "record":
		r.recordFailure(spanOf(at), check)
		return
	case "throw":
		// A production throw can end a path without asserting its guard.
		if fn := r.frame.function; check != nil || row.RuntimeFailure && fn.Valid() && r.production(fn) {
			l.by = byThrow
		}
	case "end_function":
		l.by, l.to, l.settled = byFailure, r.frame.target, true
	case "end_test":
		l.settled = true
	case "end_process":
		l.by = byEnd
	case "unknown":
		r.mayLeave(l, at, check)
		r.unknown(unknown{reason: "what a failure does here", at: at, extent: graph.ConstructExtent, jumps: true})
		return
	}
	r.leaveBy(l, at, check)
}

func (r *reading) leaveBy(l leaving, at syntax.Node, check *graph.Check) {
	r.leave(l, at)
	if exits := r.region.Exits; check != nil && len(exits) > 0 {
		exits[len(exits)-1].Check = check
	}
}

// failing tells the rows whose failure stops the code after it.
func failing(row *frameworks.CheckRow) bool { return row.Failure != "record" }
