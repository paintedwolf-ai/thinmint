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
	observations     []*constraintObservation
	complete         bool
	incompleteCauses []*graph.Unknown
	incompleteNotes  []UnknownEntry
}

func (info *operationInsight) addCause(u *graph.Unknown) {
	if u != nil && !slices.Contains(info.incompleteCauses, u) {
		info.incompleteCauses = append(info.incompleteCauses, u)
	}
}

func (info *operationInsight) addNote(e UnknownEntry) {
	if e.Reason != "" && !slices.Contains(info.incompleteNotes, e) {
		info.incompleteNotes = append(info.incompleteNotes, e)
	}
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
	case "variant":
		if c.Variant == "Some" {
			return "presence"
		}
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
	if expected.ShapeKind == graph.SequenceLiteral || expected.Kind == "collection" && len(expected.Args) > 0 {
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
func (s observationStep) under(base *graph.Value, independent bool) observationStep {
	if weak := s.kind == "presence" || s.kind == "type" || s.kind == "cardinality"; weak && s.direct && independent {
		s.part = part{s.v, s.kind}
	}
	return observationStep{base, "projection", false, s.part}
}

type observer struct {
	*arena
	index  map[*graph.Operation]*operationInsight
	writes map[*graph.Value][]*graph.Operation
	budget int
	closed bool
}

func (a *arena) insights(t *graph.Test) map[*graph.Operation]*operationInsight {
	if a.indexed == nil {
		a.indexed = make(map[*graph.Test]map[*graph.Operation]*operationInsight)
	}
	if m, ok := a.indexed[t]; ok {
		return m
	}
	empty := t.ChecksClosed() && len(t.Checks) == 0 && len(t.Paths) == 1 && t.IsPathSuccessful(t.Paths[0]) && !t.Paths[0].Unknown
	b := observer{arena: a, index: make(map[*graph.Operation]*operationInsight, len(t.Operations)), writes: map[*graph.Value][]*graph.Operation{}, budget: 65536, closed: !t.Skipped && !t.HasWrites && (jointPath(t) || empty)}
	a.indexed[t] = b.index
	b.collect(t)
	return b.index
}

func (b *observer) collect(t *graph.Test) {
	a := b.arena
	for _, op := range t.Operations {
		info := &operationInsight{complete: true}
		b.index[op] = info
		for _, v := range op.Results {
			if v.Unknown || v.Killed {
				info.complete = false
			}
		}
		for _, e := range op.Effects {
			if e.Subject == nil || e.Escapes {
				info.complete = false
				continue
			}
			if e.Kind == "write" {
				b.writes[e.Subject] = append(b.writes[e.Subject], op)
			}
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
	reach, wide := graph.NewReach(t.Unknowns), t.Widest() > graph.VariableExtent
	for _, op := range t.Operations {
		info := b.index[op]
		touches, supported := make([]graph.Touch, 0, len(op.Results)), true
		for _, v := range op.Results {
			touch := reach.At(v)
			reached, uncertain := touch.Any()
			touches = append(touches, touch)
			supported = supported && !wide && !reached && !uncertain
		}
		if b.budget <= 0 || !b.closed || !supported {
			info.complete = false
			if b.budget <= 0 {
				info.addNote(UnknownEntry{Reason: "observation analysis budget exhausted", Extent: "operation", Span: op.Span})
			}
			for i, u := range t.Unknowns {
				if u.Extent >= graph.ConstructExtent {
					info.addCause(u)
					continue
				}
				var anyBounded, anyUncertain bool
				var hit bool
				for _, touch := range touches {
					reached, uncertain, bounded := touch.Of(i)
					if reached {
						info.addCause(u)
						hit = true
						break
					}
					if bounded {
						anyBounded = true
					} else if uncertain {
						anyUncertain = true
					}
				}
				if !hit {
					if anyBounded {
						info.addNote(UnknownEntry{Reason: "reach traversal bound exhausted", Extent: "operation", Span: op.Span})
					} else if anyUncertain {
						info.addNote(UnknownEntry{Reason: "inconclusive dependency reach (" + u.Reason + ")", Extent: u.Extent.String(), Span: u.Site})
					}
				}
			}
		}
		if len(info.observations) == 0 {
			// A known call outside the code under test only passes on what it got.
			if !op.Discarded && (op.Production || op.MayBeProduction || op.Unknown) {
				info.complete = false
			}
			if op.Discarded && (info.complete || len(t.Checks) == 0) && len(op.Effects) == 0 && (op.Summary == nil || len(op.Summary.Checks) == 0) {
				info.observations = append(info.observations, &constraintObservation{operation: op, kind: "execution", uncertain: !info.complete, independent: query.Unknown})
			}
		}
		n := a.wrap(op)
		n.Fields["observations"] = many(a, info.observations)
		if info.complete {
			delete(n.Incomplete, "observations")
		}
	}
}

// An opaque consumer can constrain the result through an alias, a
// projection or a transformation. Follow each uncertain input once.
func (b *observer) opaqueUses(t *graph.Test) {
	byCall := map[*graph.Operation]*graph.Unknown{}
	for _, u := range t.Unknowns {
		if u.Call != nil {
			byCall[u.Call] = u
		}
	}
	var queue []opaqueUse
	for _, v := range t.Values {
		if v.Origin != nil && v.Origin.Unknown && graph.SizeOf(v) == nil {
			u := byCall[v.Origin]
			for _, d := range v.Deps {
				queue = append(queue, opaqueUse{val: d, cause: u})
			}
		}
		// A lookup that fails for want of its key is a check of the key.
		if v.NeedsKey && len(v.Args) > 1 {
			for _, key := range v.Args[1:] {
				queue = append(queue, opaqueUse{val: key})
			}
		}
	}
	b.leaveOpen(queue)
}

// opaqueUse is a value that something reads which is not known.
type opaqueUse struct {
	val   *graph.Value
	cause *graph.Unknown
}

// leaveOpen says of each call that a value comes from that it may be checked in
// more ways than those that are seen.
func (b *observer) leaveOpen(queue []opaqueUse) {
	seen := map[*graph.Value]bool{}
	for len(queue) > 0 && b.budget > 0 {
		b.budget--
		cur := queue[0]
		queue = queue[1:]
		if cur.val == nil {
			continue
		}
		if info := b.index[cur.val.Origin]; info != nil {
			info.complete = false
			info.addCause(cur.cause)
		}
		if seen[cur.val] {
			continue
		}
		seen[cur.val] = true
		for _, d := range cur.val.Deps {
			queue = append(queue, opaqueUse{val: d, cause: cur.cause})
		}
	}
}

// outputOf is what is known of how a result of a call depends on its arguments.
func outputOf(op *graph.Operation, v *graph.Value) *graph.Output {
	if op.Summary == nil {
		return nil
	}
	i := slices.IndexFunc(op.Summary.Outputs, func(o *graph.Output) bool { return o.Result == v && o.Complete })
	if i < 0 {
		return nil
	}
	return op.Summary.Outputs[i]
}

func (b *observer) check(c *graph.Check) {
	if len(c.Operands) == 0 || c.Kind == "condition" {
		b.closed = false
		return
	}
	actual := c.Operands[0]
	var want *graph.Value
	if len(c.Operands) > 1 {
		want = c.Operands[1]
		if _, ok := literal(actual); (ok || actual.Kind == "null") && (c.Kind == "equal" || c.Kind == "not_equal" || c.Kind == "identity") {
			actual, want = want, actual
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
	var open []opaqueUse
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
			b.closed = false
			if op := v.PossibleWriter; b.index[op] != nil && op.Path == c.Path && op.End <= c.Start {
				info := b.index[op]
				info.complete = false
				for _, k := range []string{"effect", s.kind} {
					info.observations = append(info.observations, &constraintObservation{operation: op, expected: want, check: c, kind: k, uncertain: true, independent: query.Unknown})
					if k == "effect" && s.kind == "effect" {
						break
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
				info.complete = false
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
			work = append(work, s.under(parent, b.independence(want, v) == query.True))
		} else if op != nil {
			switch out := outputOf(op, v); {
			case out != nil && out.Identity != nil:
				next = nil
				work = append(work, observationStep{out.Identity, s.kind, s.direct, s.part})
			case out != nil:
				next = out.Inputs
			case op.Summary != nil || !op.Pure:
				// Nothing says what the result takes from the arguments.
				for _, d := range next {
					open = append(open, opaqueUse{val: d})
				}
				next = nil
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
	b.leaveOpen(open)
}
