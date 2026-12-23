package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// response is what a double does when it is called: how is a word of the key sets,
// or empty for a new value that the double makes itself.
type response struct {
	how     string
	value   *graph.Value
	settles string
}

const (
	givesMember = "what it gives"
	nextMember  = "what it gives next"
	givenKind   = "given"
)

// configure says what a double does from here on.
func (r doubles) configure(on *graph.Value, s checks.Step, original *graph.Value) {
	g := response{how: s.Row.Sets, value: r.givenBy(s), settles: s.Row.Settles}
	switch {
	case vague(s) || g.how != "" && g.how != "failure" && g.value == nil, s.Row.Original == "by":
		g.how = "unknown"
	case g.how == "" && s.Row.Original == "called":
		g.how, g.value = "original", original
	case g.how == "" && s.Row.Original != "not_called":
		g.how = "unknown"
	}
	at := r.memberSlot(on, givesMember)
	if before := r.now.env.get(at); before != nil && !s.Row.Once {
		// Which of two different kinds of answer wins depends on the framework.
		if b := r.about[before].given; b == nil || b.how != g.how && b.how != "" && b.how != "original" {
			g.how = "unknown"
		}
	}
	known := r.about[on]
	known.answers = true
	r.about[on] = known
	v := r.made(s.At, givenKind)
	r.about[v] = about{given: &g}
	if !s.Row.Once {
		r.set(at, v)
		return
	}
	at = r.memberSlot(on, nextMember)
	next := r.derived(s.At, givenKind)
	if before := r.now.env.get(at); before != nil {
		if before.Kind != givenKind {
			g.how = "unknown"
		}
		next.Args = slices.Clone(before.Args)
	}
	next.Args = append(next.Args, v)
	r.set(at, next)
}

// vague says that a row leaves open what the double gives. The keys in the list
// say nothing about that.
func vague(s checks.Step) bool {
	return slices.ContainsFunc(s.Unknown, func(key string) bool {
		return !slices.Contains([]string{"operands", "members", "yields", "gives", "matcher"}, key)
	})
}

// givenBy is the value that a row says a double gives.
func (r *reading) givenBy(s checks.Step) *graph.Value {
	for _, o := range s.Operands {
		if o.Role != "result" {
			continue
		}
		if o.Node.Valid() {
			return r.valueOf(o.Node)
		}
		if o.Value.Form != "" {
			return r.literal(s.At, syntax.LiteralValue{Form: o.Value.Form, Value: o.Value.Text, Complete: true})
		}
	}
	return nil
}

// answering reads a call that a double may answer. It is false where the call
// runs what it names.
func (c call) answering() (*graph.Value, bool) {
	callee := c.at.One(syntax.PartCallee)
	if !callee.Valid() || c.callee == nil || !c.now.live() {
		return nil, false
	}
	is, sure := c.settled(c.callee)
	from := c.from
	if callee.Kind() == syntax.Name {
		from = c.slotOf(c.Identity(callee).Binding)
	}
	in := c.standing.in[from]
	if len(in) == 0 {
		if sure && c.about[is].answers {
			v := c.operation()
			c.answer(is, v)
			return v, true
		}
		return nil, false
	}
	original := in[0].first
	if sure && is == original {
		return nil, false
	}
	v := c.operation()
	if fn := c.about[original].runs; fn != nil {
		c.describe(v.Origin, fn.node, c.summary(fn.node))
	}
	v.Origin.Total, v.Origin.Pure = false, false
	replaced, inner := perhaps, (*graph.Value)(nil)
	start := len(c.test.Operations)
	if sure {
		replaced, inner = c.answer(is, v)
	} else {
		c.unclear(v, "a double may answer this call")
	}
	if replaced == yes {
		replaced = c.reached(v.Origin, start)
	}
	made := slices.IndexFunc(in, func(d *double) bool { return d.value == is })
	for i, d := range in {
		switch r := d.made.Replacement; {
		case replaced == perhaps || replaced == yes && made < 0:
			r.Possible = append(r.Possible, v.Origin)
		case replaced == yes && i == made:
			r.Answered = append(r.Answered, v.Origin)
		}
	}
	if replaced == no {
		// The call of the original stands for itself.
		v.Origin.Production, v.Origin.Target, v.Origin.StableTarget = false, "", ""
	}
	if inner != nil {
		return inner, true
	}
	return v, true
}

// settled is the one value that a value is on every path here.
func (w *state) settled(v *graph.Value) (*graph.Value, bool) {
	var one *graph.Value
	for i := range w.now.paths {
		is := w.now.paths[i].on(v)
		if one != nil && is != one {
			return v, false
		}
		one = is
	}
	return one, one != nil && one.Kind != joinKind
}

// answer does what the value that stands there does when it is called. It says
// whether that took the place of the original, unless the original ran inside.
func (c call) answer(is, v *graph.Value) (verdict, *graph.Value) {
	known := c.about[is]
	if known.runs != nil {
		return yes, c.enter(known.runs)
	}
	if !known.answers {
		c.unclear(v, "what stands there is not known")
		return perhaps, nil
	}
	g := c.next(is)
	switch {
	case g == nil:
		c.unclear(v, "what a double does is not known")
		return perhaps, nil
	case g.how == "implementation" || g.how == "original":
		fn := c.about[g.value].runs
		if fn == nil {
			c.unclear(v, "what a double runs is not known")
			return perhaps, nil
		}
		return yes, c.apply(fn)
	case g.how == "failure" && g.settles != "failure":
		c.fail(g.value)
		return yes, nil
	}
	v.Origin.Total = g.how != "results"
	if g.value != nil {
		v.Deps = append(v.Deps, g.value)
	}
	if g.settles == "failure" {
		c.about[v] = about{later: func() *graph.Value { c.fail(g.value); return nil }}
	}
	if g.how == "results" {
		c.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, c.at, nil)
	}
	return yes, nil
}

// next takes what a double gives to this call. It is nil if that is not known.
func (c call) next(on *graph.Value) *response {
	at := c.memberSlot(on, nextMember)
	if once := c.now.env.get(at); once != nil {
		is, sure := c.settled(once)
		if !sure || is.Kind != givenKind {
			return nil
		}
		if len(is.Args) > 0 {
			rest := c.derived(c.at, givenKind, slices.Clone(is.Args[1:])...)
			c.set(at, rest)
			return usable(c.about[is.Args[0]].given)
		}
	}
	is, sure := c.settled(c.now.env.get(c.memberSlot(on, givesMember)))
	if !sure {
		return nil
	}
	return usable(c.about[is].given)
}

func usable(g *response) *response {
	if g == nil || g.how == "unknown" {
		return nil
	}
	return g
}

// unclear marks a call of which it is not known what answers it.
func (c call) unclear(v *graph.Value, reason string) {
	v.Origin.Unknown = true
	reach := c.reachable(v, c.values())
	c.unknown(unknown{reason: reason, at: c.at, extent: graph.CallExtent, call: v.Origin, reach: reach, mayCheck: true, mayExit: true})
}

// mayBeAnswered notes a call that is not resolved while a double stands. It may
// call what was replaced, by a name of its own or in a function it is given.
func (c call) mayBeAnswered(op *graph.Operation, reach []*graph.Value) {
	callee := c.at.One(syntax.PartCallee)
	known := callee.Valid() && c.Identity(callee).Outcome != resolve.Unknown
	if known && !slices.ContainsFunc(reach, func(v *graph.Value) bool { return c.about[v].runs != nil }) {
		return
	}
	for _, d := range c.standing.begun {
		if is, sure := c.settled(c.now.env.get(d.at)); !sure || is == d.value {
			d.made.Replacement.Possible = append(d.made.Replacement.Possible, op)
		}
	}
}

// reached says whether a double took the place of the original: not where the
// original ran inside it.
func (c call) reached(op *graph.Operation, from int) verdict {
	ran := no
	for _, x := range c.test.Operations[from:] {
		if x != op && x.Target != "" && x.Target == op.Target {
			ran = max(ran, c.everywhere(x))
		}
	}
	return yes - ran
}

// fail throws what a double was told to throw.
func (c call) fail(value *graph.Value) {
	l := leaving{by: byThrow, value: value, failure: failure{unknown: true}}
	if f := c.about[value].failure; f != nil {
		l.failure = *f
	}
	c.leave(l, c.at)
}

// everywhere says on how many of the paths here something happened.
func (w *state) everywhere(what any) verdict {
	if !w.now.live() {
		return perhaps
	}
	some, all := false, true
	for _, p := range w.now.paths {
		on := p.last.has(what)
		some, all = some || on != no, all && on == yes
	}
	switch {
	case some && all:
		return yes
	case some:
		return perhaps
	}
	return no
}

func (e *event) has(what any) verdict {
	for ; e != nil; e = e.before {
		if e.what == what {
			return yes
		}
		if two, ok := e.what.(either); ok {
			a, b := two[0].has(what), two[1].has(what)
			if a == b {
				return a
			}
			return perhaps
		}
	}
	return no
}
