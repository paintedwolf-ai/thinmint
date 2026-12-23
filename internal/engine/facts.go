package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func truth(v bool) query.Truth {
	if v {
		return query.True
	}
	return query.False
}

// closure holds the backward slice of one value. An entry is true when every
// step to it is certain and false when some step crosses an unresolved call.
type closure struct {
	seen      map[*graph.Value]bool
	otherwise query.Truth
}

type flowClosure struct {
	reach    map[*graph.Value]closure
	incoming map[*graph.Value][]*graph.Value
	indexed  map[*graph.Test]bool
}

func (fc *flowClosure) indexFlows(t *graph.Test) {
	if t == nil {
		return
	}
	if fc.indexed == nil {
		fc.indexed = map[*graph.Test]bool{}
	}
	if fc.indexed[t] {
		return
	}
	fc.indexed[t] = true
	if len(t.Flows) == 0 && len(t.Values) > 0 {
		t.BuildFlows()
	}
	if fc.incoming == nil {
		fc.incoming = map[*graph.Value][]*graph.Value{}
	}
	for _, fe := range t.Flows {
		if fe != nil && fe.From != nil && fe.To != nil {
			fc.incoming[fe.To] = append(fc.incoming[fe.To], fe.From)
		}
	}
}

// An unresolved call receives its inputs, but its result need not depend on
// them. A summarized return that names an input is a separate, certain step.
func certainFlow(from, to *graph.Value) bool {
	if to.Origin == nil || !to.Origin.Unknown || to.Kind != "call" {
		return true
	}
	if to.Name == "await" && len(to.Args) == 1 && to.Args[0].Awaited {
		return true
	}
	uses := func(vs []*graph.Value) (n int) {
		for _, v := range vs {
			if v == from {
				n++
			}
		}
		return n
	}
	inputs := uses(to.Args)
	if to.Receiver == from {
		inputs++
	}
	return to.Origin.Summary != nil && uses(to.Deps) > inputs
}

// Many rules ask about the same operand. Traverse each backward slice once.
func (fc *flowClosure) depends(from, on *graph.Value) query.Truth {
	if from == on {
		return query.True
	}
	c := fc.backward(from)
	if certain, reached := c.seen[on]; reached {
		if certain {
			return query.True
		}
		return query.Unknown
	}
	return c.otherwise
}

// mayUse reports that on was an input somewhere before from, even when an
// unresolved call leaves the dependence itself unproved.
func (fc *flowClosure) mayUse(from, on *graph.Value) bool {
	_, reached := fc.backward(from).seen[on]
	return reached
}

func (fc *flowClosure) backward(from *graph.Value) closure {
	if fc.reach == nil {
		fc.reach = make(map[*graph.Value]closure)
	}
	c, ok := fc.reach[from]
	if !ok {
		c = fc.slice(from)
		if len(fc.reach) < 256 {
			fc.reach[from] = c
		}
	}
	return c
}

func (fc *flowClosure) slice(from *graph.Value) closure {
	c := closure{map[*graph.Value]bool{}, query.False}
	todo, uncertain := []*graph.Value{from}, []*graph.Value(nil)
	for certain := true; len(todo) > 0; {
		if len(c.seen) >= 4096 {
			c.otherwise = query.Unknown
			break
		}
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if _, seen := c.seen[v]; v != nil && !seen {
			c.seen[v] = certain
			if v.Unknown {
				c.otherwise = query.Unknown
			}
			for _, source := range fc.incoming[v] {
				if certainFlow(source, v) {
					todo = append(todo, source)
				} else {
					uncertain = append(uncertain, source)
				}
			}
		}
		if len(todo) == 0 {
			// Certain steps come first, so a value both reach stays certain.
			todo, uncertain, certain = uncertain, nil, false
		}
	}
	return c
}

// unknownReaches is the single source of truth shared by unknown_reaches,
// YAML test.reached, and thinmint facts entity attribution, delegating to
// graph.Unknown.Reaches so Go (Test.Reached / Supports), YAML, and facts agree.
func unknownReaches(u *graph.Unknown, target *graph.Value) query.Truth {
	if u == nil || target == nil {
		return query.False
	}
	if u.Extent > graph.VariableExtent {
		return query.Unknown
	}
	reached, uncertain := u.Reaches(target)
	if reached {
		return query.True
	}
	if uncertain {
		return query.Unknown
	}
	return query.False
}
func (a *arena) fact(name string, x []any) query.Truth {
	if name == "contains" {
		return truth(slices.Contains(x[0].([]*node), x[1].(*node)))
	}
	if name == "same" {
		if x[0] != x[1] && mayBeSame(x[0], x[1]) {
			return query.Unknown
		}
		return truth(x[0] == x[1])
	}
	n := x[0].(*node)
	var other any
	if len(x) > 1 {
		if w, ok := x[1].(*node); ok {
			other = w.Data
		}
	}
	switch v := n.Data.(type) {
	case *graph.Loop:
		if name == "truncating_loop" {
			if v.Guard != nil && v.Guard.IterKind == graph.IteratorUnknown {
				return query.Unknown
			}
			return truth(v.Truncating)
		}
		return truth(v.Items)
	case *constraintObservation:
		if v.uncertain {
			return query.Unknown
		}
		switch name {
		case "establishes":
			return truth(v.kind == x[1].(string))
		case "direct_observation":
			return truth(v.direct)
		case "weak_part":
			return truth(v.part.v != nil)
		case "independent_expectation":
			return v.independent
		}
	case *graph.Test:
		switch name {
		case "nonexact":
			d, ok := requirements(v)
			if !ok {
				return query.Unknown
			}
			return truth(!slices.ContainsFunc(d.checks, func(c constraint) bool { return c.op == "equal" }))
		case "on_modeled_path":
			chk, _ := other.(*graph.Check)
			onPath, known := v.OnModeledPath(chk)
			if !known {
				return query.Unknown
			}
			return truth(onPath)
		case "checks_nothing_on":
			route, _ := other.(*graph.Path)
			nothing, known := v.ChecksNothingOn(route)
			if !known {
				return query.Unknown
			}
			return truth(nothing)
		case "occurs":
			if route, _ := other.(*graph.Path); v.Occurs(route) {
				return query.True
			}
			return query.Unknown
		case "always_taken":
			if route, _ := other.(*graph.Path); v.AlwaysTaken(route) {
				return query.True
			}
			return query.Unknown
		case "all_paths_exit_before":
			chk, _ := other.(*graph.Check)
			exited, known := v.AllPathsExitBefore(chk)
			if !known {
				return query.Unknown
			}
			return truth(exited)
		case "skipped":
			if v.MaySkip {
				return query.Unknown
			}
			return truth(v.Skipped)
		case "has_subtests":
			return truth(v.HasSubtests)
		case "calls_resolved":
			// An unseen call may or may not check something, so it is never false.
			// An opaque construct or declaration can hide a call.
			for _, u := range v.Unknowns {
				if u.Extent != graph.VariableExtent {
					return query.Unknown
				}
			}
			// A call into production code keeps what it could not resolve on the
			// operation, not on the test.
			for _, op := range v.Operations {
				if op.Unknown {
					return query.Unknown
				}
			}
			return query.True
		case "explicit_failure":
			fails, known := v.ExplicitFailure()
			if !known {
				return query.Unknown
			}
			return truth(fails)
		case "file_constant":
			ans, ok := a.fileConstant(v, other.(*graph.Value))
			if !ok {
				return query.Unknown
			}
			a.answers[x[1].(*node).ID+"file_constant"] = ans
			return query.True
		case "alternatives":
			_, second, ok := alternativesWitness(v, other.(*graph.Value))
			if ok == query.True {
				a.answers[name+":"+x[1].(*node).ID] = second
			}
			return ok
		case "consistent":
			ans, ok := literal(x[2].(*node).Data.(*graph.Value))
			if !ok {
				return query.Unknown
			}
			res := a.consistent(v, other.(*graph.Value), ans)
			if res == query.True {
				a.answers[name+":"+x[1].(*node).ID+":"+x[2].(*node).ID] = ans
			}
			return res
		case "wide_tolerance":
			return wideTolerance(v, other.(*graph.Check))
		case "accepts_effect":
			mode := x[2].(string)
			ans, ok := omitWrite(v, other.(*graph.Operation))
			if ok {
				a.answers[name+":"+x[1].(*node).ID+mode] = ans
				return query.True
			}
			return query.Unknown
		case "accepts_iteration":
			l := other.(*graph.Loop)
			if proof, ok := a.constantIteration(v, l); ok {
				if a.iterations == nil {
					a.iterations = map[*graph.Loop]iterationProof{}
				}
				a.iterations[l] = proof
				return query.True
			}
			return query.Unknown
		case "accepts_sequence":
			ans, tr := sequenceReplacement(v, other.(*graph.Value))
			if tr == query.True {
				a.answers[name+":"+n.ID+":"+x[1].(*node).ID] = ans
			}
			return tr
		case "accepts_empty_collection":
			ans, res := acceptsEmptyCollection(a.depends, v, other.(*graph.Value))
			if res == query.True {
				a.answers[name+":"+n.ID+":"+x[1].(*node).ID] = ans
			}
			return res
		case "accepts":
			mode := x[2].(string)
			ans, tr := replacementTruth(v, other.(*graph.Value), mode)
			if tr == query.True {
				a.answers[name+":"+x[1].(*node).ID+mode] = ans
			}
			return tr
		case "same_operation", "same_setup", "distinct_inputs":
			return compareCases(v, other.(*graph.Test), name)
		}
	case *graph.Value:
		if other == nil && len(x) > 1 {
			return a.valueFact(name, v, x[1])
		}
		return a.valueFact(name, v, other)
	case *graph.Check:
		switch name {
		case "check_kind":
			if v.Kind == "condition" {
				return query.Unknown
			}
			return truth(observationKind(v) == x[1].(string))
		case "accepts_literal":
			subject, predicate, supported := lower(v)
			candidate, ok := scalarInput(other.(*graph.Value))
			if !supported || !ok || subject.Unknown || subject.Killed || (subject.Type != "" && subject.Type != candidate.Kind) {
				return query.Unknown
			}
			return predicate.eval(candidate)
		case "complementary":
			return complementary(v, other.(*graph.Value))
		case "direct_operands":
			if len(v.Original) == 0 || len(v.Operands) != len(v.Original) {
				return query.Unknown
			}
			for i, operand := range v.Operands {
				if v.Original[i] != operand.Raw {
					return query.False
				}
			}
			return query.True
		case "same_spelling":
			return truth(len(v.Original) == 2 && v.Original[0] == v.Original[1])
		case "check_operator":
			want := x[1].(string)
			if v.Kind == "inert" && v.Variant == graph.PerhapsInert {
				return query.Unknown
			}
			if want == "inert" {
				return truth(v.Kind == "inert")
			}
			if v.Kind == "condition" {
				return query.Unknown
			}
			return truth(v.Kind == want)
		case "check_variant":
			return truth(v.Variant == x[1].(string))
		case "single_operand":
			return truth(len(v.Operands) == 1)
		case "binary_operands":
			return truth(len(v.Operands) == 2)
		case "has_controls":
			return truth(len(v.Controls) > 0)
		case "modeled_check":
			if v.Kind == "condition" || v.Kind == "inert" {
				return query.Unknown
			}
			return query.True
		case "root_failure":
			if v.Kind == "throws" && v.Variant == "unknown_failure" {
				return query.Unknown
			}
			return truth(v.Kind == "throws" && (v.Variant == "root_failure" || v.Variant == "any"))
		case "binds_caught":
			return truth(v.Caught != nil)
		case "inspects_caught":
			target := other.(*graph.Check)
			if v == target || target.Caught == nil {
				return query.False
			}
			for _, op := range v.Operands {
				if graph.ValueDependsOn(op, target.Caught) {
					return query.True
				}
			}
			return query.False
		case "lost_oracle":
			return lostOracle(v, other.(*graph.Check))
		case "independently_constrains", "observes_effect":
			return a.relation(v, other.(*graph.Operation), name)
		}
	case *graph.Effect:
		if name == "escapes" {
			return truth(v.Escapes)
		}
		if name == "has_subject" {
			return truth(v.Subject != nil)
		}
		return query.Unknown
	case *graph.Operation:
		switch name {
		case "observations_complete":
			if n.Incomplete["observations"] {
				return query.Unknown
			}
			return query.True
		case "iterated_membership":
			return iteratedMembership(v, other.(*graph.Loop))
		case "mock_setup":
			return truth(v.MockSetup)
		case "fallible":
			return truth(!v.Total && !v.MockSetup)
		case "compatible_failure":
			ok, known := graph.OperationCompatibleFailure(v, other.(*graph.Check))
			// A broad expectation fits any failure, but the call must have one.
			if !known || ok && len(v.FailureExits)+len(v.FailureTypes) == 0 {
				return query.Unknown
			}
			return truth(ok)
		case "multi_failure_exit":
			return truth(len(v.FailureExits) >= 2)
		case "configured_value":
			return configuredValue(v, other.(*graph.Value))
		case "returned_expression":
			return returnedExpression(v, other.(*graph.Value))
		case "production":
			if v.Production {
				return query.True
			}
			if v.Unknown || v.MayBeProduction {
				return query.Unknown
			}
			return query.False
		case "same_target":
			w := other.(*graph.Operation)
			if v.Target == "" || w.Target == "" {
				return query.Unknown
			}
			return truth(v.Target == w.Target)
		case "same_inputs":
			return equalInputs(v, other.(*graph.Operation))
		case "same_state":
			if closedCall(v) && closedCall(other.(*graph.Operation)) {
				return query.True
			}
			return query.Unknown
		case "replaces":
			w := other.(*graph.Operation)
			if r := v.Replacement; r != nil {
				if slices.Contains(r.Possible, w) {
					return query.Unknown
				}
				return truth(slices.Contains(r.Answered, w))
			}
			if v.PatchTarget == "" {
				return query.False
			}
			if w == nil || w.Target == "" {
				return query.Unknown
			}
			return truth(v.PatchTarget == w.Target)
		}
		if v.Unknown {
			return query.Unknown
		}
		switch name {
		case "pure":
			return truth(v.Pure)
		case "total":
			return truth(v.Total)
		}
	case *graph.Region:
		switch name {
		case "region_kind":
			if v.MayBe != "" && v.MayBe == x[1].(string) {
				return query.Unknown
			}
			return truth(v.Kind == x[1].(string))
		case "settled":
			if v.SettledUnknown {
				return query.Unknown
			}
			return truth(v.Settled)
		case "block_region":
			return truth(v.Variant == "block")
		case "region_encloses":
			chk := other.(*graph.Check)
			if chk == nil {
				return query.False
			}
			owner := a.checkOwner[chk]
			if owner == nil {
				return query.Unknown
			}
			return truth(owner.RegionEncloses(v, chk))
		}
	case *graph.Exit:
		switch name {
		case "exit_kind":
			return truth(v.Kind == x[1].(string))
		case "unconditional_exit":
			return truth(v.Unconditional)
		case "exit_caught":
			return truth(v.Caught)
		case "exit_check":
			chk := other.(*graph.Check)
			return truth(v.Check != nil && v.Check == chk)
		case "precedes_in_region":
			chk := other.(*graph.Check)
			if v.Region == nil || chk == nil {
				return query.False
			}
			owner := a.checkOwner[chk]
			if owner == nil {
				return query.Unknown
			}
			return truth(owner.ExitPrecedes(v, chk))
		}
	case *graph.FlowEdge:
		if name == "flow_kind" {
			return truth(v.Kind == x[1].(string))
		}
	case *graph.Unknown:
		switch name {
		case "unknown_extent":
			var want graph.Extent
			switch x[1].(string) {
			case "call":
				want = graph.CallExtent
			case "variable":
				want = graph.VariableExtent
			case "construct":
				want = graph.ConstructExtent
			case "declaration":
				want = graph.DeclarationExtent
			}
			return truth(v.Extent == want)
		case "unknown_reaches":
			return unknownReaches(v, other.(*graph.Value))
		}
	case *graph.Path:
		if v.Unknown {
			return query.Unknown
		}
		switch name {
		case "equality_branch":
			if v.Guard == nil || v.Guard.Unknown {
				return query.Unknown
			}
			switch v.Guard.Name {
			case "==", "===":
				return truth(v.TookThen)
			case "!=", "!==":
				return truth(!v.TookThen)
			}
			return query.Unknown
		}
	case *[]*graph.Test:
		if name == "accepts_family" {
			mode := x[1].(string)
			if prior, seen := a.answers[name+":"+n.ID+mode]; seen {
				if prior.Kind == "" {
					return query.Unknown
				}
				return query.True
			}
			a.answers[name+":"+n.ID+mode] = answer{}
			if ans, ok := familyReplacement(*v, mode); ok {
				a.answers[name+":"+n.ID+mode] = ans
				return query.True
			}
		}
	case *change:
		val, ok := literal(other.(*graph.Value))
		if !ok {
			return query.Unknown
		}
		return v.replay(val, name == "accepts_before")
	}
	return query.Unknown
}

// mayBeSame says that two nodes are values of one place, with code between them
// that may have changed it.
func mayBeSame(x, y any) bool {
	a, ok := x.(*node)
	b, also := y.(*node)
	if !ok || !also {
		return false
	}
	v, ok := a.Data.(*graph.Value)
	w, also := b.Data.(*graph.Value)
	return ok && also && v != nil && w != nil && v.MayStillBe(w)
}

func (a *arena) valueFact(name string, v *graph.Value, other any) query.Truth {
	if name == "flows_to" {
		return a.depends(other.(*graph.Value), v)
	}
	if name == "input_to" {
		if from := other.(*graph.Value); !a.mayUse(from, v) {
			return a.depends(from, v)
		}
		return query.True
	}
	if name == "ambient" {
		if !v.Ambient && madeByOpenCall(v) {
			return query.Unknown
		}
		return truth(v.Ambient)
	}
	if name == "records" {
		if v.Records == "record" { // no row says what it holds
			return query.Unknown
		}
		return truth(other == v.Records)
	}
	if name == "same_recording" {
		o, _ := other.(*graph.Value)
		return sameRecording(v, o)
	}
	if name == "production_value" {
		return ofProduction(v, map[*graph.Value]bool{})
	}
	if name == "testing_handle" {
		return truth(v.IsTestingHandle())
	}
	if v.Unknown {
		return query.Unknown
	}
	x, lit := literal(v)
	switch name {
	case "error_result":
		return truth(graph.GoResult(v) == "error")
	case "literal":
		return truth(lit)
	case "immutable":
		return truth(lit || v.Kind == "float" || v.Type == "text" || v.Type == "number" || v.Type == "bool")
	case "text":
		switch {
		case v.Type == "text" || v.Kind == "text":
			return query.True
		case v.Type != "" || lit || v.Kind == "collection" || v.Kind == "closure" || v.Kind == "float":
			return query.False
		}
		return query.Unknown
	case "empty_value":
		return truth(lit && x.empty())
	case "always_truthy":
		if !v.AlwaysTruthy && v.Type == "" && v.Origin != nil && v.Origin.Unknown && slices.Contains(v.Origin.Results, v) {
			return query.Unknown // it may give something that waits
		}
		return truth(v.AlwaysTruthy)
	case "possibly_empty_iterable":
		possible, known := graph.EmptyIteration(v)
		if !known {
			return query.Unknown
		}
		return truth(possible)
	case "quantifier_kind":
		return truth(v.Kind == "quantifier" && v.Name == other.(string))
	case "true_literal":
		return truth(lit && x.Kind == "bool" && x.Raw == "true")
	case "size":
		if v.SizeKind == graph.SizeUnknown {
			return query.Unknown
		}
		return truth(graph.SizeOf(v) != nil)
	case "boolean":
		return truth(v.Kind == "bool" || v.Type == "bool")
	case "number":
		return truth(v.Kind == "number" || v.Kind == "float" || v.Type == "number")
	case "wildcard":
		if !v.Wildcard && v.Origin != nil && v.Origin.Unknown {
			return query.Unknown // the call may give a matcher
		}
		return truth(v.Wildcard)
	case "double_derived":
		if !v.Double || !v.DoubleAutoMembers || v.DoubleConfigured {
			return query.False
		}
		if v.Origin != nil {
			if v.Origin.Unknown {
				return query.Unknown
			}
			return truth(v.Origin.Configuration == nil)
		}
		return query.True
	case "null_literal":
		return truth(v.Kind == "null")
	case "collection":
		return truth(v.Kind == "collection")
	case "killed":
		return truth(v.Killed)
	case "same_value":
		w := other.(*graph.Value)
		y, ok := literal(w)
		if v == w || ok && lit {
			return truth(v == w || x == y)
		}
		return query.Unknown
	}
	return query.Unknown
}
func (a *arena) relation(c *graph.Check, op *graph.Operation, name string) query.Truth {
	if len(c.Operands) == 0 || c.Kind == "condition" {
		return query.Unknown
	}
	var sources []*graph.Value
	switch name {
	case "observes_effect":
		for _, e := range op.Effects {
			if e.Subject == nil || e.Escapes {
				return query.Unknown
			}
			sources = append(sources, e.Subject)
		}
	default:
		sources = op.Results
	}
	if len(sources) == 0 {
		return query.Unknown
	}
	hits := 0
	for _, arg := range c.Operands {
		if name == "observes_effect" && slices.Contains(op.Results, arg) {
			continue
		}
		for _, src := range sources {
			d := a.depends(arg, src)
			if d == query.Unknown {
				return d
			}
			if d == query.True {
				hits++
				break
			}
		}
	}
	if name == "independently_constrains" {
		return truth(hits > 0 && (len(c.Operands) == 1 || hits < len(c.Operands)))
	}
	return truth(hits > 0)
}
func valuesKey(vs []*graph.Value, shape bool) string {
	var keys []string
	for _, v := range vs {
		k := v.Key()
		if shape {
			k = v.Shape()
		}
		keys = append(keys, k)
	}
	return strings.Join(keys, "\x00")
}
func checkKey(c *graph.Check, shape bool) string {
	return c.Kind + "\x00" + valuesKey(c.Operands, shape)
}

// madeByOpenCall says that a value depends on what a call gave that nothing
// resolved.
func madeByOpenCall(v *graph.Value) bool {
	seen := map[*graph.Value]bool{nil: true}
	for next := []*graph.Value{v}; len(next) > 0; {
		v := next[len(next)-1]
		next = next[:len(next)-1]
		if seen[v] {
			continue
		}
		seen[v] = true
		if v.Origin != nil && slices.Contains(v.Origin.Results, v) {
			if v.Origin.Unknown {
				return true
			}
			continue // what a function makes of the environment is up to it
		}
		next = append(next, v.Deps...)
	}
	return false
}

// ofProduction tells whether a value comes from the code under test: from a call
// of it or from what one of its modules holds, also if the test computed with it.
func ofProduction(v *graph.Value, seen map[*graph.Value]bool) query.Truth {
	if v == nil || seen[v] {
		return query.False
	}
	seen[v] = true
	if v.OfProduction || v.Origin != nil && v.Origin.Production {
		return query.True
	}
	out := query.False
	if v.Unknown || v.MayBeOfProduction || v.Origin != nil && (v.Origin.Unknown || v.Origin.MayBeProduction) {
		out = query.Unknown
	}
	for _, d := range slices.Concat(v.Deps, v.Args) {
		switch ofProduction(d, seen) {
		case query.True:
			return query.True
		case query.Unknown:
			out = query.Unknown
		}
	}
	return out
}

func doubleOf(v *graph.Value) *graph.Value {
	if v == nil {
		return nil
	}
	if v.Records != "" {
		return v.Receiver
	}
	return v
}

// recordingOps collects the distinct non-receiver operation origins of a double
// recording in O(len(v.Deps)). ok is false if any dependency lacks an origin.
func recordingOps(v, double *graph.Value) (map[*graph.Operation]struct{}, bool) {
	ops := make(map[*graph.Operation]struct{})
	for _, dep := range v.Deps {
		if dep == nil || dep == double {
			continue
		}
		if dep.Origin == nil {
			return nil, false
		}
		ops[dep.Origin] = struct{}{}
	}
	return ops, true
}

// directCallTo reports whether op is a direct call to the exact double da
// (not a helper that merely received da, and not a sibling member sharing a
// parent receiver).
func directCallTo(op *graph.Operation, da *graph.Value) bool {
	if op == nil || da == nil {
		return false
	}
	return slices.ContainsFunc(op.Results, func(r *graph.Value) bool {
		if r == nil {
			return false
		}
		if r.Receiver == da {
			return true
		}
		return da.Kind == "member" && da.Name != "" && len(da.Args) > 0 &&
			r.Receiver == da.Args[0] && strings.HasSuffix(op.Name, "."+da.Name)
	})
}

// sameRecording reports whether recorded value a observes the same single
// direct call to the exact same double as recorded value b.
func sameRecording(a, b *graph.Value) query.Truth {
	if a == nil || b == nil {
		return query.Unknown
	}
	da, db := doubleOf(a), doubleOf(b)
	if da == nil || db == nil {
		return query.Unknown
	}
	if da != db {
		if da.MayStillBe(db) {
			return query.Unknown
		}
		return query.False
	}
	if a.Unknown || b.Unknown || a.Records == "" || b.Records == "" {
		return query.Unknown
	}
	opsA, okA := recordingOps(a, da)
	opsB, okB := recordingOps(b, db)
	if !okA || !okB || len(opsA) == 0 || len(opsB) == 0 {
		return query.Unknown
	}
	if len(opsA) != len(opsB) || len(opsA) != 1 {
		return query.Unknown
	}
	var only *graph.Operation
	for op := range opsA {
		if _, has := opsB[op]; !has {
			return query.Unknown
		}
		only = op
	}
	if !directCallTo(only, da) {
		return query.Unknown
	}
	return query.True
}
