package lower

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// response is what a double does when it is called: how is a word of the key sets,
// or empty for a new value that the double makes itself.
type response struct {
	how         string
	value       *graph.Value
	settles     string
	independent bool // the row rules out a call to the original
}

const (
	givesMember = "what it gives"
	unsetMember = "what it gives when nothing is set"
	nextMember  = "what it gives next"
	givenKind   = "given"
)

// configure says what a double does from here on.
func (r doubles) configure(on *graph.Value, s checks.Step, original *graph.Value) {
	g := response{how: s.Row.Sets, value: r.givenBy(s), settles: s.Row.Settles, independent: s.Row.Original == "not_called"}
	switch {
	case vague(s) || len(s.Gaps) > 0 || g.how != "" && g.how != "failure" && g.value == nil, s.Row.Original == "by":
		g.how = "unknown"
	case g.how == "" && s.Row.Original == "called":
		g.how, g.value = "original", original
	case g.how == "" && s.Row.Original != "not_called":
		g.how = "unknown"
	}
	possible, transient := (stage{&r.state}).affected(on)
	if len(possible) > 0 {
		member := givesMember
		if s.Row.Once {
			member = nextMember
		}
		for _, d := range possible {
			spread{&r.state}.lose(r.memberSlot(d.value, member), on)
		}
	}
	if transient {
		return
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
		if o.Role != frameworks.AsResult {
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

// A binding supplies the actual value with its own members and registrations.
// An opaque selection or answer supplies neither. Neither permits dispatch
// through the declaration of the name that received the value.
type supplyKind uint8

const (
	noSupply supplyKind = iota
	bindingSupply
	opaqueSupply
)

type supplySource struct {
	kind supplyKind
	by   *graph.Value // answering double, if known
}

func (s *standing) supply(v, by *graph.Value) {
	s.recordSupply(v, opaqueSupply, by)
}

func (s *standing) recordSupply(v *graph.Value, kind supplyKind, by *graph.Value) {
	if s.supplied == nil {
		s.supplied = make(map[*graph.Value]supplySource)
	}
	source := s.supplied[v]
	source.kind = max(source.kind, kind)
	if source.by == nil {
		source.by = by
	}
	s.supplied[v] = source
}

func (w *ways) supplyOf(v *graph.Value) supplyKind {
	if v == nil || len(w.standing.supplied) == 0 {
		return noSupply
	}
	if v.Kind != graph.JoinKind && v.Was == nil {
		return w.standing.supplied[v].kind
	}
	var kind supplyKind
	v.AnyOrigin(func(x *graph.Value) bool {
		w.cost.Work++
		kind = max(kind, w.standing.supplied[x].kind)
		if w.overBudget() {
			kind = opaqueSupply
		}
		return kind == opaqueSupply
	})
	return kind
}

// answering reads a call that a double may answer. It is false where the call
// runs what it names.
func (c call) answering() (*graph.Value, bool) {
	callee := c.at.One(syntax.PartCallee)
	if !callee.Valid() || c.callee == nil || !c.now.live() {
		return nil, false
	}
	is, sure := c.settled(c.callee)
	in := c.standing.in[c.from]
	if possible := (stage{&c.state}).possible(is); len(possible) != 0 {
		v := c.operation()
		if !c.byProduction() {
			for _, d := range possible {
				d.made.Replacement.Possible = append(d.made.Replacement.Possible, v.Origin)
			}
		}
		c.unclear(v, "a double may answer this call")
		return v, true
	}
	if len(in) == 0 {
		if sure && (c.about[is].answers || c.standing.loose[is]) {
			v := c.operation()
			if _, inner := c.answer(is, v); inner != nil {
				return inner, true
			}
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
	if sure {
		v.Origin.Effects = nil // the function itself does not run
		replaced, inner = c.answer(is, v)
	} else {
		c.unclear(v, "a double may answer this call")
	}
	// Prefer a fresh registration of the same object. Another owner can
	// also restore an object whose registration was consumed.
	made := slices.IndexFunc(in, func(d *double) bool { return d.value == is && !d.ended(c.now.env) })
	if sure && made < 0 {
		made = slices.IndexFunc(in, func(d *double) bool { return d.value == is })
	}
	for i, d := range in {
		switch r := d.made.Replacement; {
		case i != made && d.absent(c.now):
		case c.byProduction(): // it helps what the test calls, and is not that itself
		case replaced == perhaps || replaced == yes && made < 0:
			r.Possible = append(r.Possible, v.Origin)
		case replaced == yes && i == made:
			r.Answered = append(r.Answered, v.Origin)
		}
	}
	if replaced == no {
		// The call of the original stands for itself.
		v.Origin.Production, v.Origin.MayBeProduction, v.Origin.Target, v.Origin.StableTarget = false, false, "", ""
	}
	if inner != nil {
		return inner, true
	}
	return v, true
}

// settled is the one value that a value is on every path here.
func (w *ways) settled(v *graph.Value) (*graph.Value, bool) {
	var one *graph.Value
	for i := range w.now.paths {
		is := w.now.paths[i].on(v)
		if one != nil && is != one {
			return v, false
		}
		one = is
	}
	return one, one != nil && one.Kind != graph.JoinKind
}

// answer does what the value that stands there does when it is called. It says
// whether that took the place of the original, unless the original ran inside.
func (c call) answer(is, v *graph.Value) (verdict, *graph.Value) {
	known := c.about[is]
	if known.runs != nil {
		return c.delegate(v.Origin, known.runs, c.enter)
	}
	if !known.answers {
		c.unclear(v, "what stands there is not known")
		if c.standing.loose[is] {
			c.perhapsAnother(v)
		}
		return perhaps, nil
	}
	c.standing.supply(v, is)
	g, promise := c.next(is), c.standing.promises[is]
	switch {
	case g == nil:
		c.unclear(v, "what a double does is not known")
		if is.DoubleAutoMembers {
			c.perhapsAnother(v)
		}
		return perhaps, nil
	case g.how == "implementation" || g.how == "original":
		fn := c.about[g.value].runs
		if fn == nil || promise == yes {
			c.unclear(v, "what a double runs is not known")
			return perhaps, nil
		}
		// Installing a spy can save a declaration without reading its body.
		recordDeclarationLoss(&c.state, v, fn.node)
		replaced, result := c.delegate(v.Origin, fn, c.apply)
		if promise == perhaps {
			v.Origin.Unknown = true
			return replaced, nil
		}
		return replaced, result
	case promise == perhaps:
		if g.how == "results" {
			c.addDeps(v, g.value)
			c.sequence(c.at)
		} else {
			c.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, c.at, nil)
		}
		v.Origin.Unknown = true
		if is.DoubleAutoMembers {
			c.perhapsAnother(v)
		}
		if g.how == "results" {
			return perhaps, nil
		}
		return yes, nil
	case g.how == "results":
		c.addDeps(v, g.value)
		if g.settles != "" || promise == yes {
			c.about[v] = deferredResult(func(at syntax.Node) *graph.Value {
				c.sequence(at)
				return v
			})
		} else {
			c.sequence(c.at)
		}
		if !g.independent {
			return perhaps, nil
		}
		return yes, nil
	case promise == yes && g.settles == "":
		g = &response{how: g.how, value: g.value, settles: "value"}
		if g.how == "failure" {
			g.settles = "failure"
		}
	}
	if g.how == "failure" && g.settles != "failure" {
		c.fail(g.value)
		return yes, nil
	}
	v.Origin.Total = true
	switch {
	case g.how == "" && is.DoubleAutoMembers:
		result := c.unset(is, c.at)
		if g.settles == "" {
			return yes, result
		}
		c.about[v] = deferredResult(func(syntax.Node) *graph.Value { return result })
	case g.how == "" || g.settles == "failure":
	case g.settles == "value":
		v.Origin.ConfiguredReturn = g.how == "value"
		c.about[v] = deferredResult(func(syntax.Node) *graph.Value { return v })
	case g.how == "value" && c.about[g.value].answers:
		return yes, g.value
	case g.how == "value":
		v.Origin.ConfiguredReturn = true
		if g.value != nil {
			c.represent(v, g.value)
		}
	}
	if g.value != nil {
		c.addDeps(v, g.value)
	}
	if g.settles == "failure" {
		c.about[v] = deferredResult(func(syntax.Node) *graph.Value { c.fail(g.value); return nil })
	}
	return yes, nil
}

// The next answer can return or throw, including on exhaustion. Neither
// continuation proves that a later check runs.
func (c call) sequence(at syntax.Node) {
	c.tell(unknown{reason: "the next answer in a sequence", at: at, extent: graph.VariableExtent, ofPath: true})
	c.now = c.now.uncertainContinuation()
	c.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, at, nil)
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
	c.standing.supply(v, nil)
	v.Origin.Unknown = true
	reach := c.reachable(v, c.values())
	c.unknown(unknown{reason: reason, at: c.at, extent: graph.CallExtent, call: v.Origin, reach: reach, mayCheck: true, mayExit: true})
}

// A restored object can outlive its undo registration.
func (d *double) absent(f flow) bool {
	if !d.ended(f.env) {
		return false
	}
	v := f.env.get(d.at)
	for i := range f.paths {
		if is := f.paths[i].on(v); is == d.value || is != nil && is.Kind == graph.JoinKind {
			return false
		}
	}
	return true
}

// mayBeAnswered notes a call that is not resolved while a double stands. It may
// call what was replaced, by a name of its own or in a function it is given.
func (c call) mayBeAnswered(op *graph.Operation, reach []*graph.Value) {
	callee := c.at.One(syntax.PartCallee)
	known := callee.Valid() && c.Identity(callee).Outcome != resolve.Unknown
	if c.byProduction() || known && !slices.ContainsFunc(reach, func(v *graph.Value) bool { return c.about[v].runs != nil }) {
		return
	}
	for _, d := range c.standing.begun {
		if d.absent(c.now) {
			continue
		}
		if is, sure := c.settled(c.now.env.get(d.at)); !sure || is == d.value {
			d.made.Replacement.Possible = append(d.made.Replacement.Possible, op)
		}
	}
}

// readSlot takes the possible replacements at selection. A saved method
// can be called after a restore, or saved before a later installation.
func (w stage) readSlot(at *slot, n syntax.Node) *graph.Value {
	possible := w.overlap(at)
	if len(possible) == 0 {
		v := w.now.env.get(at)
		if at != nil && at.stood != 0 && v == at.first && !w.damaged[v].Valid() {
			// A restored original may have been installed by the spy itself.
			if fn := w.about[v].runs; fn != nil {
				recordDeclarationLoss(w.state, v, fn.node)
			}
		}
		return v
	}
	for _, d := range w.standing.in[at] {
		if !d.absent(w.now) {
			possible = append(possible, d)
		}
	}
	v := w.uncertain(n)
	if w.standing.selected == nil {
		w.standing.selected = make(map[*graph.Value][]*double)
	}
	w.standing.selected[v] = possible
	return v
}

// A held object has its own slot even if its origin is unknown. Another
// receiver can denote the same object, but only for the same member while
// the replacement stands. Local variables can hold earlier, saved methods.
func (w stage) overlap(from *slot) []*double {
	if len(w.standing.begun) == 0 || from == nil {
		return nil
	}
	name := from.memberName()
	if name == "" {
		return nil
	}
	var possible []*double
	w.cost.Work += len(w.standing.begun)
	for _, d := range w.standing.begun {
		if d.at == from || d.at.memberName() != name || !w.openReceiver(d.at) && !w.openReceiver(from) {
			continue
		}
		if v, sure := w.settled(w.now.env.get(d.at)); (!sure || v == d.value || v.Unknown) && !d.absent(w.now) {
			possible = append(possible, d)
		}
	}
	return possible
}

func (s *slot) memberName() string {
	if b := s.name; b.Scope.Valid() && (b.Scope.Kind() == syntax.Module || b.Scope.Kind() == syntax.Class) {
		return b.Name
	}
	return s.member
}

func (w stage) openReceiver(s *slot) bool {
	v := s.object
	if v == nil || v.Double || v.Kind == collectionKind {
		return false
	}
	// A seeded method is a function definition in the original slot.
	// Looking a method up through an opaque receiver only yields a member.
	if s.first != nil && s.first.Kind == functionKind {
		return false
	}
	known := w.about[v]
	return known.owner == nil && known.instance == nil
}

// An external name can reach the same binding through another root.
// Without a public module name, only the selected member can be compared.
// Neither observation establishes that the double actually answered.
func (c call) mayBeReplaced(made []*graph.Operation) {
	callee := c.at.One(syntax.PartCallee)
	if len(c.standing.begun) == 0 || !callee.Valid() || c.byProduction() {
		return
	}
	name := c.Identity(callee).FullName()
	member := ""
	if name == "" && callee.Kind() == syntax.Member {
		of := c.Identity(callee.One(syntax.PartObject))
		if of.Outcome == resolve.Definite && of.Decl.Kind() == syntax.Module {
			member = callee.One(syntax.PartName).Name()
		}
	}
	for _, d := range c.standing.begun {
		maybe := name != "" && strings.HasSuffix(d.away, "."+name) ||
			d.module && member != "" && d.at.name.Name == member
		if !maybe || c.now.env.get(d.at) != d.value {
			continue
		}
		for _, op := range made {
			if op.Span == spanOf(c.at) {
				d.made.Replacement.Possible = append(d.made.Replacement.Possible, op)
			}
		}
	}
}

// byProduction says that production code makes the call, not the test.
func (c call) byProduction() bool {
	by := c.frame.function
	return by.Valid() && c.production(by)
}

// Only an implementation can delegate by running code. Uncertainty about
// which value a double supplies does not by itself imply delegation.
func (c call) delegate(op *graph.Operation, fn *closure, run func(*closure) *graph.Value) (verdict, *graph.Value) {
	from, gaps := len(c.test.Operations), len(c.test.Unknowns)
	result := run(fn)
	ran := no
	if len(c.test.Unknowns) > gaps {
		ran = perhaps
	}
	for _, x := range c.test.Operations[from:] {
		if x.Target != "" && x.Target == op.Target {
			ran = max(ran, c.everywhere(x))
			if c.overBudget() {
				return perhaps, result
			}
		} else if x.Production || x.MayBeProduction || x.Unknown {
			// A summarized call can delegate without recording its callees.
			ran = max(ran, perhaps)
		}
	}
	return yes - ran, result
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
func (w *ways) everywhere(what any) verdict {
	if !w.now.live() {
		return perhaps
	}
	some, all := false, true
	seen := map[*event]verdict{}
	for _, p := range w.now.paths {
		on := w.has(p.last, what, seen)
		if w.overBudget() {
			return perhaps
		}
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
