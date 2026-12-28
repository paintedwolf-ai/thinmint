package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// One link per checked binding. A check of a projection is never evidence
// for whole-result equality, even when the final comparison is exact.
type constraintObservation struct {
	operation        *graph.Operation
	result, expected *graph.Value
	check            *graph.Check
	kind             string
	independent      query.Truth
	direct           bool
	uncertain        bool
	part             part
}

// Related tests can constrain a shared result. Each check belongs only
// to the test that made it, even when the call came from its parent.
func (o *constraintObservation) localTo(t *graph.Test) bool {
	return o.check == nil || !slices.Contains(t.Elsewhere, o.check)
}

// part is a part of a result, and the weak thing that a check says of it. The
// check says no more than that of the whole.
type part struct {
	v    *graph.Value
	kind string // presence, type or cardinality
}

// says names what the check establishes, and of which part.
func (o *constraintObservation) says() string {
	if o.part.v != nil {
		return o.part.kind + " of " + o.part.v.Raw
	}
	return o.kind
}

type operationInsight struct {
	observations []*constraintObservation
	// Whether more observations exist is open if there is a cause, a note or an
	// unknown that touches a result, so it is never open without a reason.
	causes []*graph.Unknown // calls that are not followed and may check a result
	notes  []UnknownEntry
	// A test can have many operations and unknowns, so what one does to the
	// other is a bit, and is named only for one who asks.
	within *graph.Test // set if they count
	touch  graph.Touch
	wide   bool
	before int // how many notes come before those about the unknowns
}

func (info *operationInsight) complete() bool {
	return len(info.causes) == 0 && len(info.notes) == 0 && !info.touched()
}

func (info *operationInsight) touched() bool {
	if info.within == nil {
		return false
	}
	reached, uncertain := info.touch.Any()
	return reached || uncertain || info.wide
}

// heldOpenBy says whether an unknown is a cause. i is its place in the test.
func (info *operationInsight) heldOpenBy(i int, u *graph.Unknown) bool {
	return slices.Contains(info.causes, u) || info.within != nil && i < len(info.within.Unknowns) && info.reachedBy(i, u)
}

func (info *operationInsight) reachedBy(i int, u *graph.Unknown) bool {
	reached, _, _ := info.touch.Of(i)
	return reached || u.Extent >= graph.ConstructExtent
}

// reasons lists every note, in the order in which they were found.
func (info *operationInsight) reasons(op *graph.Operation) []UnknownEntry {
	if info.within == nil {
		return info.notes
	}
	out := slices.Clone(info.notes[:info.before])
	for i, u := range info.within.Unknowns {
		if info.reachedBy(i, u) {
			continue
		}
		if _, uncertain, bounded := info.touch.Of(i); bounded {
			out = append(out, UnknownEntry{Reason: "reach traversal bound exhausted", Extent: "operation", Span: op.Span})
		} else if uncertain {
			out = append(out, UnknownEntry{Reason: "inconclusive dependency reach (" + u.Reason + ")", Extent: u.Extent.String(), Span: u.Site})
		}
	}
	return append(out, info.notes[info.before:]...)
}

// leave notes what about an operation is not known.
func (info *operationInsight) leave(op *graph.Operation, why string) {
	info.addNote(UnknownEntry{Reason: why, Extent: "operation", Span: op.Span})
}

func (info *operationInsight) addCause(u *graph.Unknown) {
	if u != nil && !slices.Contains(info.causes, u) {
		info.causes = append(info.causes, u)
	}
}

func (info *operationInsight) addNote(e UnknownEntry) {
	if e.Reason != "" && !slices.Contains(info.notes, e) {
		info.notes = append(info.notes, e)
	}
}

// A constructor tests a discriminant. A non-null value alone cannot satisfy it.
func constructorPresence(c *graph.Check) bool {
	return c != nil && c.Kind == "present" && c.Variant == "constructor"
}

func observationKind(c *graph.Check) string {
	switch c.Kind {
	case "equal", "array_equal", "numpy_equal":
		return "equality"
	case "type":
		return "type"
	case "length", "not_length", "nonempty":
		return "cardinality"
	case "contains", "excludes":
		return "membership"
	case "present":
		return "presence"
	case "not_equal":
		for _, v := range c.Operands {
			if v.Kind == "null" {
				return "presence"
			}
		}
	case "interaction":
		return "effect"
	}
	return "relationship"
}

func (a *arena) independence(expected, result *graph.Value) query.Truth {
	if expected == nil {
		return query.True
	}
	if expected.Unknown || expected.Killed {
		return query.Unknown
	}
	if expected.Kind == "type" || expected.Kind == "null" {
		return query.True
	}
	if _, ok := literal(expected); ok {
		return query.True
	}
	if result == nil {
		return query.Unknown
	}
	if a.depends(expected, result) == query.True {
		return query.False
	}
	// Distinct calls can consult the same implementation or shared state.
	if expected.Kind == "collection" && len(expected.Args) > 0 {
		for _, v := range expected.Args {
			if _, ok := literal(v); !ok {
				return query.Unknown
			}
		}
		return query.True
	}
	return query.Unknown
}

type observationStep struct {
	v      *graph.Value
	kind   string
	direct bool
	part   part
}

// under is the step from a part to the object that has it.
func (a *arena) under(s observationStep, base, want *graph.Value) observationStep {
	weak := s.kind == "presence" || s.kind == "type" || s.kind == "cardinality"
	if weak && s.direct && a.independence(want, s.v) == query.True {
		s.part = part{s.v, s.kind}
	}
	return observationStep{base, "projection", false, s.part}
}

type observer struct {
	*arena
	index  map[*graph.Operation]*operationInsight
	writes map[*graph.Value][]*graph.Operation
	rows   map[*graph.Value]*rowFields
	opened map[*graph.Value]bool // what leaveOpen went through
	budget int
	open   *UnknownEntry // why not every check of the test is known, if so
}

func (a *arena) insights(t *graph.Test) map[*graph.Operation]*operationInsight {
	if a.indexed == nil {
		a.indexed = make(map[*graph.Test]map[*graph.Operation]*operationInsight)
	}
	if m, ok := a.indexed[t]; ok {
		return m
	}
	empty := t.ChecksClosed() && len(t.Checks) == 0 && len(t.Paths) == 1 && t.IsPathSuccessful(t.Paths[0]) && !t.Paths[0].Unknown
	b := observer{arena: a, index: make(map[*graph.Operation]*operationInsight, len(t.Operations)), writes: map[*graph.Value][]*graph.Operation{}, opened: map[*graph.Value]bool{}, budget: 65536}
	switch {
	case t.Skipped:
		b.leave("the test is skipped", t.Span)
	case t.HasWrites:
		b.leave("the test writes to its own values", t.Span)
	case !empty && !jointPath(t):
		b.leave("not every check runs each time the test passes", t.Span)
	}
	a.indexed[t] = b.index
	b.indexRows(t.Loops)
	b.collect(t)
	return b.index
}

// leave notes why other checks of the test may exist or not run. The first
// reason is enough.
func (b *observer) leave(why string, at graph.Span) {
	if b.open == nil {
		b.open = &UnknownEntry{Reason: why, Extent: "declaration", Span: at}
	}
}

func (b *observer) collect(t *graph.Test) {
	a := b.arena
	for _, op := range t.Operations {
		info := &operationInsight{}
		b.index[op] = info
		for _, v := range op.Results {
			if v.Unknown || v.Killed {
				info.leave(op, "what the call returns is not known")
			}
		}
		if effectsOpen(op) {
			info.leave(op, "what the call changes is not known")
		}
		for _, e := range op.Effects {
			if e.Subject == nil {
				info.leave(op, "the call may change something that the test does not hold")
				continue
			}
			b.writes[e.Subject] = append(b.writes[e.Subject], op)
		}
	}
	b.opaqueUses(t)
	for _, c := range slices.Concat(t.Checks, t.Elsewhere) {
		if b.budget <= 0 {
			break
		}
		b.check(c)
	}
	if b.budget <= 0 {
		a.observationLimit = true
	}
	wide := t.Widest() > graph.VariableExtent
	for _, op := range t.Operations {
		info := b.index[op]
		for _, v := range op.Results {
			info.touch = info.touch.Join(t.Touched(v))
		}
		reached, uncertain := info.touch.Any()
		supported := len(op.Results) == 0 || !wide && !reached && !uncertain
		if b.budget <= 0 || b.open != nil || !supported {
			if b.budget <= 0 {
				info.leave(op, "observation analysis budget exhausted")
			}
			if b.open != nil {
				info.addNote(*b.open)
			}
			info.within, info.wide, info.before = t, wide, len(info.notes)
		}
		if len(info.observations) == 0 {
			// A known call outside the code under test only passes on what it got.
			if !op.Discarded && (op.Production || op.MayBeProduction || op.Unknown) {
				info.leave(op, "no check of what the call returns is known")
			}
			if op.Discarded && (info.complete() || len(t.Checks) == 0) && effectFree(op) == query.True {
				info.observations = append(info.observations, &constraintObservation{operation: op, kind: "execution", uncertain: !info.complete(), independent: query.Unknown})
			}
		}
		n := a.wrap(op)
		n.Fields["observations"] = many(a, info.observations)
		if info.complete() {
			delete(n.Gaps, "observations")
		} else if b.budget <= 0 {
			n.Mark(query.ObservationBound, "observations")
			n.MarkFact(query.ObservationBound, "observations_complete")
		}
	}
}

// An opaque consumer can constrain the result through an alias, a
// projection or a transformation. Follow each uncertain input once.
func (b *observer) opaqueUses(t *graph.Test) {
	byCall := map[*graph.Operation]*graph.Unknown{}
	for _, u := range b.arena.unknowns(t) {
		if u.Call != nil {
			byCall[u.Call] = u
		}
	}
	for _, v := range t.Values {
		if v.Origin != nil && v.Origin.Unknown && graph.SizeOf(v) == nil {
			b.leaveOpen(v.Deps, byCall[v.Origin], "code that is not followed may check what the call returns", v.Origin.Span)
		}
		if v.NeedsKey && len(v.Args) > 1 {
			b.leaveOpen(v.Args[1:], nil, "a lookup that fails without its key is a check of the key", v.Span)
		}
	}
}

// leaveOpen says of each call that the values come from that it may be checked in
// more ways than those that are seen. The reason and its place count where no
// unknown of the test is the cause.
func (b *observer) leaveOpen(from []*graph.Value, cause *graph.Unknown, why string, at graph.Span) {
	queue := slices.Clone(from)
	for len(queue) > 0 && b.budget > 0 {
		b.budget--
		v := queue[0]
		queue = queue[1:]
		if v == nil {
			continue
		}
		if info := b.index[v.Origin]; info != nil {
			if info.addCause(cause); cause == nil {
				info.addNote(UnknownEntry{Reason: why, Extent: "operation", Span: at})
			}
		}
		if !b.opened[v] {
			b.opened[v] = true
			queue = append(queue, v.Deps...)
		}
	}
}

// outputOf is what is known of how a result of a call depends on its arguments.
func outputOf(op *graph.Operation, v *graph.Value) *graph.Output {
	i := slices.IndexFunc(op.Outputs, func(o *graph.Output) bool { return o.Result == v })
	if i < 0 {
		return nil
	}
	return op.Outputs[i]
}

func (b *observer) check(c *graph.Check) {
	if len(c.Operands) == 0 || c.Kind == "condition" {
		b.leave("a check has a condition that is not taken apart", c.Span)
		return
	}
	actual := c.Operands[0]
	var want *graph.Value
	if len(c.Operands) > 1 {
		want = c.Operands[1]
		// Orient the observation toward the value being checked.
		// The check retains its original comparison direction for replay.
		switch c.Kind {
		case "equal", "not_equal", "identity", "gt", "ge", "lt", "le":
			if _, ok := literal(actual); ok || actual.Kind == "null" {
				actual, want = want, actual
			}
		}
	}
	seen := map[*graph.Value]bool{}
	b.walk(c, actual, want, true, seen)
	if want != nil {
		if _, ok := literal(want); !ok && want.Kind != "type" {
			b.walk(c, want, actual, false, seen)
		}
	}
	for _, extra := range c.Operands[min(2, len(c.Operands)):] {
		b.walk(c, extra, nil, false, seen)
	}
}

func (b *observer) walk(c *graph.Check, actual, want *graph.Value, subject bool, seen map[*graph.Value]bool) {
	kind := observationKind(c)
	if !subject {
		kind = "relationship"
	}
	work := []observationStep{{v: actual, kind: kind, direct: subject}}
	effects := map[*graph.Operation]bool{}
	for len(work) > 0 && b.budget > 0 {
		b.budget--
		s := work[0]
		work = work[1:]
		v := s.v
		if v == nil || seen[v] {
			continue
		}
		seen[v] = true
		if v.Unknown || v.Killed {
			b.leave("a check has a value that is not known", c.Span)
			if op := v.PossibleWriter; b.index[op] != nil && op.Path == c.Path && op.End <= c.Start {
				info := b.index[op]
				info.leave(op, "the call may have written the value that a check reads")
				for _, k := range []string{"effect", s.kind} {
					info.observations = append(info.observations, &constraintObservation{operation: op, expected: want, check: c, kind: k, uncertain: true, independent: query.Unknown})
					if k == "effect" && s.kind == "effect" {
						break
					}
				}
			} else if s.direct && v.PossibleWriter == nil && !v.IndexAccess {
				// The check reads a field of this exact result. The value of
				// the field and what the check establishes remain unknown.
				if base := graph.ProjectionBase(v); base != nil && !base.Unknown && !base.Killed {
					if op := base.Origin; b.index[op] != nil && slices.Contains(op.Results, base) {
						info := b.index[op]
						info.observations = append(info.observations, &constraintObservation{operation: op, result: base, expected: want, check: c, kind: "projection", uncertain: true, independent: query.Unknown})
					}
				}
			}
			continue
		}
		for _, op := range b.writes[v] {
			b.budget--
			if b.budget <= 0 {
				break
			}
			if effects[op] || c.Path != op.Path || c.Start < op.End {
				continue
			}
			effects[op] = true
			b.index[op].observations = append(b.index[op].observations, &constraintObservation{operation: op, expected: want, check: c, kind: "effect", independent: b.independence(want, nil)})
		}
		op := v.Origin
		if info := b.index[op]; info != nil && slices.Contains(op.Results, v) {
			independent := query.Unknown
			if subject {
				independent = b.independence(want, v)
			} else {
				info.leave(op, "a check uses what the call returns, and not as its subject")
			}
			o := &constraintObservation{operation: op, result: v, expected: want, check: c, kind: s.kind, direct: s.direct, independent: independent, part: s.part}
			info.observations = append(info.observations, o)
		}
		if parent := graph.SizeOf(v); parent != nil {
			work = append(work, observationStep{parent, "cardinality", s.direct, s.part})
			continue
		}
		next := v.Deps
		if len(next) == 0 {
			next = v.Args
		}
		if parent := graph.ProjectionBase(v); parent != nil {
			if parent.Representative {
				column := b.column(parent, s, c)
				if len(column) == 0 {
					b.leaveOpen(next, nil, "the field read from an iterated row is unresolved", v.Span)
					continue
				}
				next = column
			} else {
				work = append(work, b.under(s, parent, want))
			}
		} else if op != nil {
			switch out := outputOf(op, v); {
			case out != nil && out.Identity != nil:
				next = nil
				work = append(work, observationStep{out.Identity, s.kind, s.direct, s.part})
			case out != nil && out.Complete:
				next = out.Inputs
			case out != nil || op.Summary != nil || !op.Pure:
				b.leaveOpen(next, nil, "a check reads what another call made of this result, and what that call takes from it is not known", op.Span)
				next = nil
				if out != nil {
					next = out.Inputs
				}
			}
		}
		if len(next) > b.budget-len(work) {
			b.budget = 0
			break
		}
		for _, input := range next {
			work = append(work, observationStep{v: input, kind: "relationship"})
		}
	}
}
