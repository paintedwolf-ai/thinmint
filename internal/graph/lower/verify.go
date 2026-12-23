package lower

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// received reads what a step says of the calls that a double received: the
// record of those calls, and the arguments that the step describes. How the
// arguments are compared is not in the facts, since no rule replays a call with
// other arguments.
func (r *reading) received(s checks.Step, of *graph.Value) (checks.Step, *graph.Value, []*graph.Value) {
	s.Compares = nil
	if admitsAny(s) {
		s.Unknown = append(slices.Clone(s.Unknown), "operands")
	}
	var described []*graph.Value
	for _, o := range s.Operands {
		if o.Role == frameworks.AsArguments || o.Role == frameworks.AsMatcher {
			described = append(described, r.describes(s.At, o))
		}
	}
	return s, r.calls(s.At, of), described
}

// describes is an argument of an expected call, or what stands for it.
func (r *reading) describes(at syntax.Node, o checks.Operand) *graph.Value {
	if o.Node.Valid() {
		at = o.Node
	}
	if o.Matcher == nil {
		if v := r.valueOf(o.Node); v != nil {
			return v
		}
		return r.made(at, "id")
	}
	var parts []*graph.Value
	for _, s := range o.Matcher.Steps {
		parts = append(parts, r.operands(at, s.Operands)...)
	}
	v := r.derived(at, "matcher", parts...)
	v.Wildcard = len(o.Matcher.Gaps) == 0 && len(o.Matcher.Steps) == 1 && o.Matcher.Steps[0].Row.Effect == "wildcard"
	return v
}

// admitsAny says that a check may accept every number of calls: it states a
// least number, and that is zero or not known.
func admitsAny(s checks.Step) bool {
	return !s.Negated && slices.ContainsFunc(s.Operands, func(o checks.Operand) bool {
		if o.Role != frameworks.AsCount || o.Row.Counts != "least" {
			return false
		}
		text := o.Value.Text
		if o.Node.Valid() && o.Node.Kind() == syntax.Literal {
			text = o.Node.Literal().Value
		}
		n, err := strconv.Atoi(text)
		return err != nil || n <= 0
	})
}

// calls is what a double has recorded of its calls. It is a new value each time,
// since any call may have changed it, and it depends on each that may have
// reached the double.
func (r *reading) calls(at syntax.Node, of *graph.Value) *graph.Value {
	v := r.made(at, "member")
	v.Receiver = of
	var within []*graph.Value
	placed := false
	for x := of; x != nil && len(within) < 32; {
		within = append(within, x)
		placed = placed || slices.ContainsFunc(r.standing.begun, func(d *double) bool { return d.value == x })
		if x.Kind != "member" || len(x.Args) == 0 {
			break
		}
		x = x.Args[0]
	}
	for _, op := range r.test.Operations {
		if op.MockSetup {
			continue
		}
		if placed && !op.Pure || slices.ContainsFunc(within, func(x *graph.Value) bool { return reaches(op, x) }) {
			v.Deps = append(v.Deps, op.Results...)
		}
	}
	return v
}

// reaches says that a call was given a value, or was a call of it.
func reaches(op *graph.Operation, x *graph.Value) bool {
	return slices.ContainsFunc(op.Arguments, func(a *graph.Value) bool { return graph.ValueDependsOn(a, x) }) ||
		slices.ContainsFunc(op.Results, func(v *graph.Value) bool { return graph.ValueDependsOn(v.Receiver, x) })
}

// recorded reads a member of a double that has a row, as called or call_count.
func (w *walker) recorded(n syntax.Node, object *graph.Value) (*graph.Value, bool) {
	if !w.about[object].answers {
		return nil, false
	}
	e, ok := w.asRow(n)
	if !ok || len(e.Steps) == 0 {
		return nil, false
	}
	s := e.Steps[len(e.Steps)-1]
	if s.At != n || ofDouble(s) {
		return nil, false
	}
	r := w.reading()
	r.values[n.One(syntax.PartObject)] = object
	return r.step(s), true
}

// another makes a value a double of the kind that of is, if a row says that its
// members and results are.
func (w *state) another(v, of *graph.Value) bool {
	known := w.about[of]
	if !known.answers || !of.DoubleAutoMembers {
		return false
	}
	v.Double, v.DoubleAutoMembers = true, true
	w.about[v] = about{answers: true, chain: known.chain}
	first := &graph.Value{Span: v.Span, Kind: givenKind, Raw: v.Raw}
	w.about[first] = about{given: &response{}}
	w.discover(w.memberSlot(v, givesMember), first)
	return true
}

// automatic notes that members and results of a double are doubles too.
func automatic(v *graph.Value, s checks.Step) {
	v.Double = true
	v.DoubleAutoMembers = s.Row.Members == "same" && len(s.Gaps) == 0 && len(s.Unknown) == 0
	v.DoubleConfigured = s.Row.Sets != ""
}

// unset gives the result of a call for which the double was told nothing. If
// its members were looked at before, one of them may stand for that result.
func (c call) unset(is, v *graph.Value) {
	if !c.another(v, is) {
		return
	}
	for _, s := range c.byObject[is] {
		if s.member != givesMember && s.member != nextMember {
			v.Origin.Unknown = true
		}
	}
}

// unnamed says that a call is of a member that has no row: it calls a double.
func unnamed(e checks.Expression, n syntax.Node) bool {
	return e.Value.Chain.Path != "" && len(e.Gaps) == 0 && !slices.ContainsFunc(e.Steps, func(s checks.Step) bool { return s.At == n })
}

// describing says that an operand tells of the expected call only what is
// followed.
func describing(o checks.Operand) bool {
	row := o.Row
	switch o.Role {
	case frameworks.AsArguments, frameworks.AsMatcher, frameworks.AsPosition:
	case frameworks.AsCount:
		if o.Matcher != nil || !slices.Contains([]string{"", "exactly", "least", "most"}, row.Counts) {
			return false
		}
		row.Counts = ""
	case frameworks.AsCall:
		if !row.Refers {
			return false
		}
		row.Refers = false
	default:
		return false
	}
	return !says(row)
}
