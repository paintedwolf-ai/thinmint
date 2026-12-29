package lower

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// checkUnknown is the kind of a check that the facts do not describe.
const checkUnknown = "condition"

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

// message is what a check says when it fails.
func (r *reading) message(s checks.Step) *graph.Value {
	for _, o := range s.Operands {
		if o.Role == frameworks.AsMessage && o.Node.Valid() {
			if s.Row.MessageOnFailure && dynamicMessage(o) {
				// The written expression is evidence even on paths where it never runs.
				v := r.made(o.Node, "id")
				v.Unknown = true
				return v
			}
			return r.valueOf(o.Node)
		}
	}
	return nil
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
		parts = append(parts, r.operands(at, &s)...)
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
// since any call may have changed it. Keep possible writes separate from
// the calls known to have reached the double.
func (r *reading) calls(at syntax.Node, of *graph.Value) *graph.Value {
	v := r.made(at, "member")
	v.Receiver = of
	var within []*graph.Value
	for x := of; x != nil && len(within) < 32; {
		within = append(within, x)
		if x.Kind != "member" || len(x.Args) == 0 {
			break
		}
		x = x.Args[0]
	}
	// An inherited replacement can be in place at the start. A stop need
	// not end every path, and an alias can outlive the installation.
	first := len(r.test.Operations)
	for _, d := range r.standing.begun {
		if slices.Contains(within, d.value) {
			if d.start.test != r.test {
				first = 0
				break
			}
			first = min(first, d.start.at)
		}
	}
	// A clear can be conditional. Older calls are no longer proof, but
	// cannot be ruled out on every path.
	clear, reset := r.standing.cleared[of]
	open := false
	for i, op := range r.test.Operations {
		if op.Setup {
			continue
		}
		answered := of != nil && len(op.Results) > 0 && r.standing.supplied[op.Results[0]].by == of
		if answered && (!reset || clear.test == r.test && i >= clear.at) {
			r.addDeps(v, op.Results...)
			if r.overBudget() {
				return v
			}
			continue
		}
		if !open {
			open = answered || i >= first && !op.Pure || slices.ContainsFunc(within, func(x *graph.Value) bool { return reaches(op, x) })
		}
	}
	if open {
		r.addDeps(v, stage{&r.state}.uncertain(at))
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
	if ok && e.Value.Sets == "value" {
		v := w.gives(object, n)
		if v == nil {
			v = w.made(n, "id")
			v.Unknown = true
		}
		return v, true
	}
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

// another makes a value a double of the kind that of is. A row says that the
// members and results of that one are.
func (w *state) another(v, of *graph.Value) {
	v.Double, v.DoubleAutoMembers = true, true
	if w.standing.loose[of] {
		w.perhapsAnother(v)
		return
	}
	w.about[v] = about{answers: true, chain: w.about[of].chain}
	if p := w.standing.promises[of]; p != no {
		w.standing.promises[v] = p
	}
	first := &graph.Value{Span: v.Span, Kind: givenKind, Raw: v.Raw}
	w.about[first] = about{given: &response{}}
	w.discover(w.memberSlot(v, givesMember), first)
}

// perhapsAnother is for a value that is such a double or something else.
func (w *state) perhapsAnother(v *graph.Value) {
	v.Double, v.DoubleAutoMembers, v.Unknown = true, true, true
	w.standing.loose[v] = true
}

// heldBy is the value that a chain starts from, or nil if it is not known.
func (r *reading) heldBy(n syntax.Node) *graph.Value {
	for n.Valid() {
		if v := r.values[n]; v != nil {
			return v
		}
		switch n.Kind() {
		case syntax.Call:
			n = n.One(syntax.PartCallee)
		case syntax.Member:
			n = n.One(syntax.PartObject)
		case syntax.Name:
			b := r.Identity(n).Binding
			if b == (resolve.Binding{}) {
				return nil
			}
			return r.now.env.get(r.slotOf(b))
		default:
			return nil
		}
	}
	return nil
}

// automatic notes that members and results of a double are doubles too. Where a
// type fixes the names, or a row leaves the members open, they only may be.
func (w *state) automatic(v *graph.Value, s checks.Step) {
	open := slices.Contains(s.Unknown, "members")
	v.Double, v.Unknown = true, v.Unknown || open
	v.DoubleAutoMembers = open || s.Row.Members != ""
	w.standing.loose[v] = s.Row.Members == "fixed" || len(s.Gaps) > 0 || len(s.Unknown) > 0
}

// unset is what a double gives that was told nothing of it: one double for all
// of its calls.
func (w *state) unset(of *graph.Value, at syntax.Node) *graph.Value {
	s := w.memberSlot(of, unsetMember)
	if v := w.now.env.get(s); v != nil {
		return v
	}
	v := w.derived(at, "call", of)
	if at.Kind() == syntax.Call {
		v.Name = nameOf(at)
	}
	w.another(v, of)
	w.discover(s, v)
	return v
}

// gives reads the member of a double that stands for what a call gives. It is
// nil if that is not known.
func (w *state) gives(of *graph.Value, at syntax.Node) *graph.Value {
	is, sure := w.settled(w.now.env.get(w.memberSlot(of, givesMember)))
	if !sure {
		return nil
	}
	switch g := w.about[is].given; {
	case g != nil && g.how == "" && of.DoubleAutoMembers:
		return w.unset(of, at)
	case g != nil && g.how == "value":
		return g.value
	}
	return nil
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
	case frameworks.AsMatcher, frameworks.AsPosition:
	case frameworks.AsArguments:
		if row.Others == "expected" { // no expected call of the facts accepts more for it
			row.Others = ""
		}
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

// expectation is a call that a test expects, until something checks that it came.
type expectation struct {
	step     checks.Step
	double   *graph.Value // whose call it is
	operands []*graph.Value
	made     []*graph.Check // by each place that verifies it
}

// expects notes an expected call. What the double then gives for it is unknown.
func (r *reading) expects(s checks.Step, calls *graph.Value, operands []*graph.Value) {
	e := &expectation{step: s, double: calls.Receiver, operands: operands}
	r.standing.expected = append(r.standing.expected, e)
	r.record(e)
	for _, o := range s.Operands {
		name := doubles{r}.text(o.Node)
		if o.Role != frameworks.AsCall || e.double == nil || name == "" {
			continue
		}
		at, _ := stage{&r.state}.placeOf(e.double, name)
		spread{&r.state}.lose(at, calls)
	}
}

// verifies makes the checks of the calls that a double expects. Of a double
// without one in sight, it is not known what is checked.
func (r *reading) verifies(s checks.Step, double *graph.Value) *graph.Value {
	some := false
	for _, e := range r.standing.expected {
		on := no
		if e.double == double {
			on = r.everywhere(e)
			if r.overBudget() {
				return nil
			}
		}
		if on == no {
			continue
		}
		some = true
		c := r.newCheck(e.step.At, string(e.step.Kind))
		r.states(c, e.step, r.calls(e.step.At, double), e.operands, false)
		recordRelation(c, e.step, false)
		if on == perhaps {
			c.Kind = checkUnknown
		}
		r.verified(s, c)
		e.made = append(e.made, c)
	}
	if !some {
		c := r.newCheck(s.At, checkUnknown, r.calls(s.At, double))
		r.verified(s, c)
	}
	return nil
}

func (r *reading) verified(s checks.Step, c *graph.Check) {
	c.Fatal = failing(s.Row)
	r.decide(s, c, nil)
}

// kept says that only variables of the function that describes an expected call
// ever held its double, and that no call got it otherwise.
func (e *expectation) kept(in *state) bool {
	if e.double == nil || slices.ContainsFunc(in.closures, func(c *closure) bool { return c.escaped }) {
		return false
	}
	own := functionAround(e.step.At)
	return !slices.ContainsFunc(in.holders[e.double], func(h holder) bool {
		return h.slot.object != nil || !h.slot.name.Scope.Valid() || functionAround(h.slot.name.Scope) != own
	}) && !slices.ContainsFunc(in.test.Operations, func(op *graph.Operation) bool { return !op.Setup && reaches(op, e.double) })
}

// settlesAtOnce says that a value is certainly not an async function.
func (w *knowledge) settlesAtOnce(v *graph.Value) bool {
	known := w.about[v]
	return known.runs != nil && !known.runs.node.Has(syntax.IsAsync) || known.owner != nil && known.owner.Outcome == resolve.Definite || known.literal != nil
}
