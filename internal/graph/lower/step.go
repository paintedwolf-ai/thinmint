package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// steps does what the tables say of a call or a whole chain. Each node of it is
// evaluated once, and values holds those that already were.
func (w *walker) steps(n syntax.Node, e checks.Expression, values map[syntax.Node]*graph.Value) *graph.Value {
	made := make([]*graph.Value, len(e.Steps))
	for i, s := range e.Steps {
		made[i] = w.step(s, values)
	}
	if len(e.Gaps) > 0 {
		return w.brokenChain(n, e, values)
	}
	if len(e.Steps) == 0 || e.Value.Is == "nothing" {
		return nil
	}
	s := e.Steps[e.Value.Step]
	if e.Value.Is == "subject" || e.Value.Is == "matched" {
		return values[s.Subject.Node]
	}
	return made[e.Value.Step]
}

// brokenChain is a chain with a link that has no row. What came before holds.
// The link and those after it may check the subject.
func (w *walker) brokenChain(n syntax.Node, e checks.Expression, values map[syntax.Node]*graph.Value) *graph.Value {
	var reach []*graph.Value
	for _, s := range e.Steps {
		reach = append(reach, values[s.Subject.Node])
	}
	c := call{at: n}
	for _, a := range n.All(syntax.PartArguments) {
		c.arguments = append(c.arguments, argument{value: w.valueOf(values, a.One(syntax.PartValue))})
	}
	v := w.operation(c)
	v.Origin.Unknown = true
	w.unknown(unknown{reason: "a link without a meaning", at: e.Gaps[0].At, extent: graph.CallExtent, call: v.Origin, reach: append(reach, c.values()...), mayCheck: true, mayExit: true})
	return v
}

// valueOf evaluates a node of a call once.
func (w *walker) valueOf(values map[syntax.Node]*graph.Value, n syntax.Node) *graph.Value {
	if !n.Valid() {
		return nil
	}
	v, ok := values[n]
	if !ok {
		v = w.eval(n)
		values[n] = v
	}
	return v
}

func (w *walker) step(s checks.Step, values map[syntax.Node]*graph.Value) *graph.Value {
	if s.Subject.Use != "" && s.Subject.Use != "value" || s.Row.Effect == "protects" {
		return w.extent(s, values, func() { w.subject(s.Subject, values) })
	}
	subject := w.valueOf(values, s.Subject.Node)
	operands := w.operands(s.Operands, values)
	for _, g := range s.Gaps {
		w.valueOf(values, g.At)
	}
	switch s.Row.Effect {
	case "check":
		return w.check(s, subject, operands)
	case "step":
		return subject
	case "failure":
		w.fail(s.At, s.Row.Failure, failure{assertion: true}, nil)
		return nil
	case "skip":
		w.skip(s, values)
		return nil
	}
	return w.effect(s, subject, operands)
}

func (w *walker) operands(from []checks.Operand, values map[syntax.Node]*graph.Value) []*graph.Value {
	var out []*graph.Value
	for _, o := range from {
		if o.Matcher != nil {
			for _, s := range o.Matcher.Steps {
				out = append(out, w.operands(s.Operands, values)...)
			}
			continue
		}
		if o.Role == "call" || o.Role == "handler" {
			continue // it describes a call that is not made, or runs later
		}
		if v := w.valueOf(values, o.Node); v != nil && o.Role != "message" {
			out = append(out, v)
		}
	}
	return out
}

// effect records a call whose row describes something other than a check.
func (w *walker) effect(s checks.Step, subject *graph.Value, operands []*graph.Value) *graph.Value {
	c := call{at: s.At}
	for _, v := range append([]*graph.Value{subject}, operands...) {
		if v != nil {
			c.arguments = append(c.arguments, argument{value: v})
		}
	}
	v := w.operation(c)
	op := v.Origin
	op.Total = harmless(s.Row)
	op.Pure = slices.Contains([]string{"size", "text", "message", "pure", "none", "nullable"}, s.Row.Effect)
	switch s.Row.Effect {
	case "double", "scoped_state":
		op.MockSetup = true
		v.Double = s.Row.Effect == "double"
	case "wildcard":
		v.Wildcard = true
	case "ambient":
		v.Ambient = true
	case "size":
		v.Kind, v.SizeKind, v.Type = "call", graph.SizeStandard, "number"
	}
	return v
}

// skip ends the test without a verdict where its condition says so. Any value
// that is not fixed leaves both ways.
func (w *walker) skip(s checks.Step, values map[syntax.Node]*graph.Value) {
	i := slices.IndexFunc(s.Operands, func(o checks.Operand) bool { return o.Role == "condition" })
	if s.Row.SkipWhen == "" || i < 0 {
		w.leave(leaving{by: bySkip, settled: true}, s.At)
		return
	}
	condition := w.valueOf(values, s.Operands[i].Node)
	if fn := w.about[condition].runs; fn != nil {
		condition = w.enter(call{at: s.At}, fn)
	}
	if condition == nil {
		condition = w.made(s.At, "id")
	}
	if s.Row.SkipWhen == "unknown" {
		condition = w.expression(s.At, "holds", condition)
	}
	base := w.fork()
	skipped, rest := w.split(condition)
	if s.Row.SkipWhen == "false" {
		skipped, rest = rest, skipped
	}
	w.now = skipped
	w.sometimes(func() { w.leave(leaving{by: bySkip, settled: true}, s.At) })
	w.now = w.join(base, rest)
}

// fail does what the failure of a check or of a failing call does.
func (w *walker) fail(at syntax.Node, how string, f failure, check *graph.Check) {
	l := leaving{by: byFailure, failure: f}
	switch how {
	case "record":
		w.now.paths = slices.Clone(w.now.paths)
		exit := &graph.Exit{Kind: byFailure, Region: w.region, Span: w.span(at), Check: check, Order: w.nextOrder(), Unconditional: !w.conditional}
		w.record(exit)
		for i := range w.now.paths {
			w.now.paths[i].failed = true
		}
		return
	case "end_function":
		l.by, l.to, l.settled = byFailure, w.frame.target, true
	case "end_test":
		l.settled = true
	case "end_process":
		l.by = byEnd
	case "unknown":
		w.mayLeave(l, at, check)
		w.unknown(unknown{reason: "what a failure does here", at: at, extent: graph.ConstructExtent, jumps: true})
		return
	}
	w.leaveBy(l, at, check)
}

func (w *walker) leaveBy(l leaving, at syntax.Node, check *graph.Check) {
	w.leave(l, at)
	if exits := w.region.Exits; check != nil && len(exits) > 0 {
		exits[len(exits)-1].Check = check
	}
}

// failing tells the rows whose failure stops the code after it.
func failing(r *frameworks.CheckRow) bool { return r.Failure != "record" }
