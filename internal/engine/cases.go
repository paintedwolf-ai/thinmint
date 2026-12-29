package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func (edit *change) residual(left, right []*graph.Check) []*graph.Check {
	counts := map[string]int{}
	for _, c := range right {
		counts[edit.keys[c]]++
	}
	var out []*graph.Check
	for _, c := range left {
		key := edit.keys[c]
		if counts[key] == 0 {
			out = append(out, c)
		} else {
			counts[key]--
		}
	}
	return out
}

// coveredOnEverySuccess computes, in one pass over t.Paths, the revision keys
// that run non-doubted on every successful modeled path of t.
func coveredOnEverySuccess(t *graph.Test, keys map[*graph.Check]string) (map[string]bool, bool) {
	if t == nil || len(t.Paths) == 0 {
		return nil, false
	}
	var covered map[string]bool
	for _, route := range t.Paths {
		if route == nil || route.Unknown {
			return nil, false
		}
		if !t.IsPathSuccessful(route) {
			continue
		}
		if covered == nil {
			covered = make(map[string]bool, len(route.Checks))
			for _, ck := range route.Checks {
				if !slices.Contains(route.Doubted, ck) {
					covered[keys[ck]] = true
				}
			}
			continue
		}
		onRoute := make(map[string]bool, len(route.Checks))
		for _, ck := range route.Checks {
			if !slices.Contains(route.Doubted, ck) {
				onRoute[keys[ck]] = true
			}
		}
		for key := range covered {
			if !onRoute[key] {
				delete(covered, key)
			}
		}
		if len(covered) == 0 {
			return covered, true
		}
	}
	if covered == nil {
		return nil, false
	}
	return covered, true
}

func sameControlValue(a, b *graph.Value, written revisionWrites) bool {
	if written.open || a == nil || b == nil || a.Unknown || b.Unknown || a.Killed || b.Killed || a.Kind != b.Kind {
		return false
	}
	if a.Origin != nil || b.Origin != nil {
		return sameSubject(a, b, written)
	}
	left, ok := operandKey([]*graph.Value{a}, written.on)
	right, valid := operandKey([]*graph.Value{b}, written.on)
	return ok && valid && left == right
}

func sameControls(before, after []*graph.Value, written revisionWrites) bool {
	if len(before) == 0 || len(before) != len(after) {
		return false
	}
	for i := range before {
		if !sameControlValue(before[i], after[i], written) {
			return false
		}
	}
	return true
}

func bypassPaths(t *graph.Test, key string, keys map[*graph.Check]string) ([]*graph.Path, bool) {
	if t == nil || len(t.Paths) == 0 {
		return nil, false
	}
	var out []*graph.Path
	for _, route := range t.Paths {
		if route == nil || route.Unknown {
			return nil, false
		}
		if !t.IsPathSuccessful(route) {
			continue
		}
		if !slices.ContainsFunc(route.Checks, func(ck *graph.Check) bool {
			return keys[ck] == key && !slices.Contains(route.Doubted, ck)
		}) {
			out = append(out, route)
		}
	}
	return out, true
}

func sameBypassPath(a, b *graph.Path, written revisionWrites) bool {
	if a == nil || b == nil || a.GuardIncomplete || b.GuardIncomplete || a.Merged || b.Merged {
		return false
	}
	if len(a.Visits) != 0 || len(b.Visits) != 0 {
		return false
	}
	if a.TookThen != b.TookThen || a.HasExit("return") != b.HasExit("return") {
		return false
	}
	return sameControlValue(a.Guard, b.Guard, written)
}

func sameCheckConditions(before, after *graph.Test, key string, keys map[*graph.Check]string, written revisionWrites) bool {
	oldBypasses, ok1 := bypassPaths(before, key, keys)
	newBypasses, ok2 := bypassPaths(after, key, keys)
	if !ok1 || !ok2 || len(oldBypasses) == 0 || len(oldBypasses) != len(newBypasses) {
		return false
	}
	bypassesMatch := true
	hasReturn := false
	for i := range oldBypasses {
		if oldBypasses[i].HasExit("return") || newBypasses[i].HasExit("return") {
			hasReturn = true
		}
		if !sameBypassPath(oldBypasses[i], newBypasses[i], written) {
			bypassesMatch = false
		}
	}
	if bypassesMatch {
		return true
	}
	if hasReturn {
		return false
	}
	var oldChecks, newChecks []*graph.Check
	for _, ck := range before.Checks {
		if keys[ck] == key {
			oldChecks = append(oldChecks, ck)
		}
	}
	for _, ck := range after.Checks {
		if keys[ck] == key {
			newChecks = append(newChecks, ck)
		}
	}
	if len(oldChecks) == 0 || len(oldChecks) != len(newChecks) {
		return false
	}
	for i := range oldChecks {
		if !sameControls(oldChecks[i].Controls, newChecks[i].Controls, written) {
			return false
		}
	}
	return true
}

// lostCheckCoverage reports whether any check in before is not guaranteed to
// run on every successful path in after and cannot be shown to keep the same
// governing conditions across revisions.
func lostCheckCoverage(before, after *graph.Test, keys map[*graph.Check]string, written revisionWrites) bool {
	afterCovered, afterOK := coveredOnEverySuccess(after, keys)
	checked := make(map[string]bool, len(before.Checks))
	for _, ck := range before.Checks {
		key := keys[ck]
		if checked[key] {
			continue
		}
		checked[key] = true
		if afterOK && afterCovered[key] {
			continue
		}
		if !sameCheckConditions(before, after, key, keys, written) {
			return true
		}
	}
	return false
}

// A summarized write may leave an input reachable through another name.
// Only follow explicit containment, not arbitrary value dependencies.
type revisionWrites struct {
	on   map[*graph.Value]*graph.Operation
	open bool
}

func writtenInputs(tests ...*graph.Test) revisionWrites {
	var writes revisionWrites
	remaining := inputLimit
	var mark func(*graph.Value, *graph.Operation)
	mark = func(v *graph.Value, by *graph.Operation) {
		if v == nil || writes.open {
			return
		}
		if prior, seen := writes.on[v]; seen {
			if prior == nil || prior == by {
				return
			}
			by = nil
		}
		if remaining == 0 {
			writes.open = true
			return
		}
		remaining--
		if _, scalar := literal(v); scalar {
			return
		}
		if writes.on == nil {
			writes.on = make(map[*graph.Value]*graph.Operation)
		}
		writes.on[v] = by
		switch v.Kind {
		case "collection", "pair", "spread":
			for _, item := range v.Args {
				mark(item, by)
			}
		}
	}
	for _, test := range tests {
		for _, op := range test.Operations {
			for _, e := range op.Effects {
				mark(e.Subject, nil)
				by := op
				if len(test.Loops) != 0 {
					by = nil
				}
				for _, v := range e.Possible {
					mark(v, by)
				}
			}
		}
	}
	return writes
}

// Match a result across revisions by the operation and inputs, allowing its
// source offset to move. Unresolved dispatch must not become a resolved call
// or switch implementation modules during the comparison.
func sameSubject(a, b *graph.Value, written revisionWrites) bool {
	if written.open || a == nil || b == nil || a.Unknown || b.Unknown || a.Kind != b.Kind {
		return false
	}
	left, ok := operandKey([]*graph.Value{a}, written.on)
	right, valid := operandKey([]*graph.Value{b}, written.on)
	if !ok || !valid || left != right {
		return false
	}
	if a.Origin == nil || b.Origin == nil {
		return a.Origin == b.Origin && a.Kind == "id"
	}
	// A lowered quantifier can have a different arity from the call.
	return a.Origin.Name == b.Origin.Name && targetPath(a.Origin) == targetPath(b.Origin) && len(a.Origin.Arguments) == len(b.Origin.Arguments)
}

// targetPath is the module of a resolved target without its source offset.
func targetPath(op *graph.Operation) string {
	if i := strings.LastIndexByte(op.Target, ':'); i >= 0 {
		return op.Target[:i]
	}
	return op.Target
}

// An independent literal was replaced with either the same binding or a
// second, proven deterministic evaluation of the same production function.
func lostOracle(before, after *graph.Check, written revisionWrites) query.Truth {
	if len(after.Operands) != 2 || len(before.Controls)+len(after.Controls) > 0 {
		return query.Unknown
	}
	identity := sameValue(before) && sameValue(after)
	if !identity && (before.Kind != "equal" || after.Kind != "equal") {
		return query.Unknown
	}
	old, _, ok := scalarConstraint(before)
	a, b := after.Operands[0], after.Operands[1]
	if !ok || old.Origin == nil || !sameSubject(old, a, written) || b.Unknown {
		return query.Unknown
	}
	if identity {
		// Separate calls can produce distinct objects. Only a comparison
		// of the very same result proves reflexive SameValue here.
		x, y := old.Origin, a.Origin
		if a != b || old.Killed || a.Killed || !closedCall(x) || !closedCall(y) {
			return query.Unknown
		}
		if !x.Production || !y.Production || x.StableTarget == "" || x.StableTarget != y.StableTarget {
			return query.Unknown
		}
		return query.True
	}
	if a == b {
		return query.True
	}
	a, i, first := resultCall(a)
	b, j, second := resultCall(b)
	if !first || !second || i != j {
		return query.Unknown
	}
	// Separate receiver instances can hold different state, even for
	// the same implementation with identical explicit arguments.
	if a.MemberCall != b.MemberCall || a.MemberCall && a.Receiver != b.Receiver {
		return query.Unknown
	}
	x, y := a.Origin, b.Origin
	if y == nil || !x.Pure || !x.Total || !y.Pure || !y.Total || !x.Production || x.Target != y.Target || !alignedInputs(x, y) {
		return query.Unknown
	}
	for i, arg := range x.Arguments {
		other := y.Arguments[i]
		if arg == other && !arg.Unknown {
			continue
		}
		if sameLiteral(arg, other, true) != query.True {
			return query.Unknown
		}
	}
	return query.True
}

// A counterexample proves a difference, but a change from one exact
// expectation to another is incomparable. Establish inclusion separately.
func preserves(old, next domain, candidates []answer) query.Truth {
	sat, open := false, false
	for _, x := range candidates {
		if x.Kind != old.kind {
			continue
		}
		prior := old.replay(x)
		if prior == query.False {
			continue
		}
		sat = sat || prior == query.True
		if now := next.replay(x); now != query.True {
			if prior == query.True && now == query.False {
				return query.False
			}
			open = true
		}
	}
	if !sat || open {
		return query.Unknown
	}
	// Integer samples cannot prove inclusion over fractional values.
	// A singleton needs only replay at its member. A strict bound
	// implies the inclusive bound at the same point.
	bounded := func(p constraint) bool { return p.defaultNumber && p.op != "equal" }
	if slices.ContainsFunc(old.checks, bounded) || slices.ContainsFunc(next.checks, bounded) {
		if len(old.checks) == 1 && len(next.checks) == 1 {
			p, q := old.checks[0], next.checks[0]
			sameCut := p.want == q.want && (p.op == q.op || p.op == "gt" && q.op == "ge" || p.op == "lt" && q.op == "le")
			if p.defaultNumber && q.defaultNumber && (p.op == "equal" || sameCut) {
				return query.True
			}
		}
		return query.Unknown
	}
	if old.kind == "number" || old.kind == "bool" {
		// candidates partitions the integer line at all comparison bounds
		// (including zero for truthiness) and enumerates both booleans.
		return query.True
	}
	for _, p := range old.checks {
		if p.op == "equal" {
			return query.True
		}
	}
	for _, q := range next.checks {
		covered := q.op == "present"
		for _, p := range old.checks {
			if p == q || old.kind == "text" && p.op == q.op && (p.op == "contains" && strings.Contains(p.want.Raw, q.want.Raw) || p.op == "excludes" && strings.Contains(q.want.Raw, p.want.Raw)) {
				covered = true
				break
			}
		}
		if !covered {
			return query.Unknown
		}
	}
	return query.True
}

// Revision candidates are generated primitive values, unlike argument
// replacements, which can lose their numeric category in an answer.
func revisionConstraint(c *graph.Check) (*graph.Value, constraint, bool) {
	if c.Kind == "condition" && len(c.Operands) == 2 {
		switch c.Variant {
		case "gt", "ge", "lt", "le":
			subject, v := c.Operands[0], c.Operands[1]
			x, ok := scalarInput(v)
			if !ok || x.Kind != "number" || v.NumberKind != graph.DefaultNumber || v.Mutated || v.Killed || subject.Mutated || subject.Killed {
				return nil, constraint{}, false
			}
			return subject, constraint{op: c.Variant, want: x, defaultNumber: true}, true
		}
	}
	return scalarConstraint(c)
}

func sameValue(c *graph.Check) bool {
	return c.Kind == "identity" && c.Variant == "same_value" && len(c.Operands) == 2
}

// SameValue can be replayed as scalar equality only where the caller
// establishes the numeric category of the replacement.
func scalarConstraint(c *graph.Check) (*graph.Value, constraint, bool) {
	if !sameValue(c) {
		return lower(c)
	}
	for i, v := range c.Operands {
		x, ok := scalarInput(v)
		if !ok {
			continue
		}
		// SameValue distinguishes signed zeros. Our integers do not.
		if v.Killed || v.Mutated || x.Kind == "number" && (v.NumberKind != graph.DefaultNumber || x.int() == 0) {
			return nil, constraint{}, false
		}
		return c.Operands[1-i], constraint{op: "equal", want: x, defaultNumber: x.Kind == "number"}, true
	}
	return nil, constraint{}, false
}

func (proof *arena) replayChange(c *change, value *graph.Value, before bool) query.Truth {
	x, ok := literal(value)
	if !ok || !c.before.ChecksClosed() || !before && !c.after.ChecksClosed() {
		return query.Unknown
	}
	// A rule can supply its own value instead of a generated candidate.
	derive := revisionConstraint
	if x.Kind == "number" && !slices.Contains(c.alternatives, value) {
		if _, exact := scalarInput(value); !exact || value.NumberKind != graph.DefaultNumber {
			derive = lower
		}
	}
	a, ok := requirements(c.before, "", derive)
	if !ok {
		return query.Unknown
	}
	if before {
		return proof.checkedReplay(c.before, a.subject, x, a.replay(x))
	}
	b, ok := requirements(c.after, a.kind, derive)
	if !ok || !sameSubject(a.subject, b.subject, proof.written) {
		return query.Unknown
	}
	return proof.checkedReplay(c.after, b.subject, x, b.replay(x))
}

// A narrow gap can hide a change to the checks without hiding a change to
// the declaration itself, such as an explicit skip.
func (proof *arena) delta(before, after *graph.Test) (c *change, known bool) {
	if before.Skipped || before.Lang != after.Lang {
		return nil, true
	}
	if before.Failed() || after.Failed() || before.Widest() > graph.VariableExtent || after.Widest() > graph.VariableExtent {
		return nil, false
	}
	if !before.ChecksClosed() || !after.ChecksClosed() {
		return &change{before: before, after: after, uncertainChecks: true, uncertainValues: true}, true
	}
	proof.written = writtenInputs(before, after)
	c = &change{before: before, after: after, keys: map[*graph.Check]string{}}
	for _, test := range []*graph.Test{before, after} {
		for _, check := range test.Checks {
			key := revisionCheckKey(check)
			if key == "" {
				// Empty sides need no matching. Otherwise the comparison
				// remains open, but facts about either revision still hold.
				c.keys = nil
				c.uncertainChecks = len(before.Checks) != 0 && len(after.Checks) != 0
				if !c.uncertainChecks {
					c.removed, c.added = before.Checks, after.Checks
				}
				c.uncertainValues = !after.Skipped && len(before.Checks) > 0
				return c, true
			}
			c.keys[check] = key
		}
	}
	c.removed = c.residual(before.Checks, after.Checks)
	c.added = c.residual(after.Checks, before.Checks)
	if after.Skipped {
		return c, true
	}
	if len(c.removed) == 0 {
		c.uncertainValues = lostCheckCoverage(before, after, c.keys, proof.written)
		return c, true
	}
	c.uncertainValues = true
	a, ok := requirements(before, "", revisionConstraint)
	b, ok2 := requirements(after, a.kind, revisionConstraint)
	if !ok || !ok2 || !sameSubject(a.subject, b.subject, proof.written) {
		return c, true
	}
	values := candidates(a, b)
	if included := preserves(a, b, values); included != query.True {
		c.uncertainValues = included == query.Unknown
		return c, true
	}
	seen := map[answer]bool{}
	for _, x := range values {
		if seen[x] || a.replay(x) != query.False || b.replay(x) != query.True || len(x.Raw) > 4096 {
			continue
		}
		seen[x] = true
		if _, blocked := replayGapFor(proof, after, b.subject, x); blocked {
			continue
		}
		v := x.value()
		if y, valid := literal(v); valid && x == y {
			c.uncertainValues = false
			c.alternatives = []*graph.Value{v}
			return c, true
		}
	}
	// Failing to produce an example proves nothing. Reverse inclusion
	// establishes that the two revisions accept the same values.
	c.uncertainValues = preserves(b, a, values) != query.True
	return c, true
}
