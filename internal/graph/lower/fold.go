package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// guarded is a value chosen by a pure branch condition without splitting paths.
// On any path where cond is known true it resolves to thenVal; where known
// false it resolves to elseVal.
type guarded struct {
	cond    *graph.Value
	thenVal *graph.Value
	elseVal *graph.Value
}

// canFoldArms reports whether arms is a simple 1- or 2-way branch whose bodies
// only select and assign values without calls, checks, exits, loops, closures,
// or observable effects.
func (b *branching) canFoldArms(arms []syntax.Node) bool {
	if !b.now.live() || b.subject != nil || b.n.Has(syntax.IsBreakable) || b.n.Label() != "" {
		return false
	}
	if len(arms) == 0 || len(arms) > 2 {
		return false
	}
	if arms[0].Has(syntax.IsFalls) || !arms[0].One(syntax.PartTest).Valid() || len(arms[0].All(syntax.PartPatterns)) > 0 {
		return false
	}
	if len(arms) == 2 {
		a1 := arms[1]
		if a1.Has(syntax.IsFalls) || a1.One(syntax.PartTest).Valid() || len(a1.All(syntax.PartPatterns)) > 0 || !leftOut(a1) {
			return false
		}
	}
	for _, arm := range arms {
		if !b.canFoldBody(arm.One(syntax.PartBody)) {
			return false
		}
	}
	return true
}

func (b *branching) canFoldBody(n syntax.Node) bool {
	if !n.Valid() {
		return true
	}
	switch n.Kind() {
	case syntax.Block:
		for _, item := range n.All(syntax.PartItems) {
			if !b.canFoldBody(item) {
				return false
			}
		}
		return true
	case syntax.Binding:
		if n.Attr(syntax.AttrForm) != "" || len(n.Ops()) > 0 {
			return false
		}
		for _, t := range n.All(syntax.PartTargets) {
			if !b.canFoldTarget(t) {
				return false
			}
		}
		for _, val := range n.All(syntax.PartValues) {
			if !b.canFoldExpr(val) {
				return false
			}
		}
		return b.canFoldExpr(n.One(syntax.PartValue))
	case syntax.Branch:
		if n.One(syntax.PartSubject).Valid() || n.Has(syntax.IsBreakable) || n.Label() != "" {
			return false
		}
		if n.Attr(syntax.AttrOrder) == "any" || n.Attr(syntax.AttrDecided) == "build" {
			return false
		}
		arms := n.All(syntax.PartArms)
		if len(arms) == 0 || len(arms) > 2 {
			return false
		}
		if arms[0].Has(syntax.IsFalls) || !arms[0].One(syntax.PartTest).Valid() || len(arms[0].All(syntax.PartPatterns)) > 0 {
			return false
		}
		if !b.canFoldExpr(arms[0].One(syntax.PartTest)) {
			return false
		}
		if len(arms) == 2 {
			a1 := arms[1]
			if a1.Has(syntax.IsFalls) || a1.One(syntax.PartTest).Valid() || len(a1.All(syntax.PartPatterns)) > 0 || !leftOut(a1) {
				return false
			}
		}
		for _, arm := range arms {
			if !b.canFoldBody(arm.One(syntax.PartBody)) {
				return false
			}
		}
		return true
	default:
		return b.canFoldExpr(n)
	}
}

func (b *branching) canFoldTarget(t syntax.Node) bool {
	switch t.Kind() {
	case syntax.Name:
		id := b.Identity(t)
		if !id.Binding.Scope.Valid() || id.Binding.Scope != b.frame.function {
			return false
		}
		return true
	case syntax.Member:
		obj := t.One(syntax.PartObject)
		if obj.Kind() != syntax.Name {
			return false
		}
		id := b.Identity(obj)
		if !id.Binding.Scope.Valid() {
			return false
		}
		v := b.now.env.get(b.slotOf(id.Binding))
		if v == nil || v.Kind == joinKind || v.Double || b.about[v].answers {
			return false
		}
		if b.watched > 0 && !v.AlwaysTruthy {
			return false
		}
		return v == b.frame.self || !v.Unknown
	default:
		return false
	}
}

func (b *branching) canFoldExpr(n syntax.Node) bool {
	if !n.Valid() {
		return true
	}
	switch n.Kind() {
	case syntax.Literal:
		return true
	case syntax.Name:
		if _, lazy := b.lazy[n.Name()]; lazy {
			return false
		}
		return !b.replaced
	case syntax.Collection:
		for _, e := range n.All(syntax.PartEntries) {
			if e.Attr(syntax.AttrSpread) != "" {
				return false
			}
			if e.Kind() == syntax.Entry {
				if key := e.One(syntax.PartKey); key.Valid() && !b.canFoldExpr(key) {
					return false
				}
				if !b.canFoldExpr(e.One(syntax.PartValue)) {
					return false
				}
			} else if !b.canFoldExpr(e) {
				return false
			}
		}
		return true
	case syntax.Member:
		obj := n.One(syntax.PartObject)
		if !b.canFoldExpr(obj) {
			return false
		}
		if obj.Kind() == syntax.Name {
			if id := b.Identity(obj); id.Binding.Scope.Valid() {
				if v := b.now.env.get(b.slotOf(id.Binding)); v != nil {
					if v.Double || b.about[v].answers {
						return false
					}
					if b.watched > 0 && !v.AlwaysTruthy {
						return false
					}
				}
			}
		} else if b.watched > 0 {
			return false
		}
		// Reject properties/descriptors that may run a getter.
		if fns, complete, _ := b.Functions(n); !complete || len(fns) > 0 {
			return false
		}
		return true
	case syntax.OperatorNode:
		opList := n.Ops()
		if len(opList) != 1 {
			return false
		}
		op := opList[0]
		if op == syntax.OpDiv || op == syntax.OpMod || op == syntax.OpAnd || op == syntax.OpOr {
			return false
		}
		ops := n.All(syntax.PartOperands)
		userOp := slices.Contains(b.rules.OperatorUser, string(op))
		for _, operand := range ops {
			if !b.canFoldExpr(operand) {
				return false
			}
			if userOp && operand.Kind() != syntax.Literal {
				return false
			}
		}
		return true
	case syntax.Branch:
		return b.canFoldBody(n)
	default:
		return false
	}
}

// tryFold lowers a pure value-selecting branch without splitting paths,
// binding each differing slot to a guarded value keyed by guard. Returns false
// when guard is already decided on every path or cannot safely be folded.
func (b *branching) tryFold(arms []syntax.Node, guard *graph.Value) bool {
	if !b.now.live() || guard == nil || b.dependsOnEnd(guard) {
		return false
	}
	if of, _ := b.verdict(guard); of != nil && of.check != nil {
		return false
	}
	if len(arms) == 1 && (chooser{b.walker}).onlyOutput(arms[0]) {
		return false
	}
	// Only fold when guard is actually undecided on at least one live path;
	// otherwise normal lowering already takes a single arm with no split.
	anyOpen := false
	for i := range b.now.paths {
		if _, known := b.truth(&b.now.paths[i], guard); !known {
			anyOpen = true
			break
		}
	}
	if !anyOpen {
		return false
	}

	savedPaths := b.now.paths
	savedEnv := b.now.env
	checksBefore, outBefore := len(b.test.Checks), len(b.out)
	opsBefore, unknownsBefore := len(b.test.Operations), len(b.test.Unknowns)
	exitsBefore, loopsBefore, closuresBefore := len(b.test.Exits), len(b.test.Loops), len(b.closures)

	// Lower then-arm on a fresh child env without multiplying paths.
	// Run inside sometimes() so assignments do not mark prior values Killed.
	b.now = flow{paths: slices.Clone(savedPaths), env: b.base.push()}
	b.sometimes(func() {
		if thenVal := b.eval(arms[0].One(syntax.PartBody)); thenVal != nil {
			b.set(b.result, thenVal)
		}
	})
	thenFlow := b.now

	// Lower else-arm (or keep base env when there is no else).
	elseFlow := flow{paths: slices.Clone(savedPaths), env: b.base.push()}
	if len(arms) == 2 {
		b.now = elseFlow
		b.sometimes(func() {
			if elseVal := b.eval(arms[1].One(syntax.PartBody)); elseVal != nil {
				b.set(b.result, elseVal)
			}
		})
		elseFlow = b.now
	}

	// Verify no observable effects, checks, exits, operations, unknowns, loops,
	// closures, or path changes occurred during either arm.
	if len(b.test.Checks) != checksBefore || len(b.out) != outBefore ||
		len(b.test.Operations) != opsBefore || len(b.test.Unknowns) != unknownsBefore ||
		len(b.test.Exits) != exitsBefore || len(b.test.Loops) != loopsBefore ||
		len(b.closures) != closuresBefore ||
		len(thenFlow.paths) != len(savedPaths) || len(elseFlow.paths) != len(savedPaths) {
		b.now = flow{paths: savedPaths, env: savedEnv}
		return false
	}

	outEnv := b.base.push()
	isDouble := func(v *graph.Value) bool {
		return v != nil && (v.Double || b.about[v].answers || b.about[v].double != nil)
	}
	for _, s := range changedSlots(b.base, []flow{thenFlow, elseFlow}) {
		if s.ofLoss {
			b.now = flow{paths: savedPaths, env: savedEnv}
			return false
		}
		v0, u0 := thenFlow.env.get(s), thenFlow.env.unset(s)
		v1, u1 := elseFlow.env.get(s), elseFlow.env.unset(s)
		if isDouble(v0) || isDouble(v1) {
			b.now = flow{paths: savedPaths, env: savedEnv}
			return false
		}
		switch {
		case u0 && u1:
		case u0:
			b.put(outEnv, s, v1)
		case u1:
			b.put(outEnv, s, v0)
		case v0 == v1:
			if v0 != b.base.get(s) || s.losses != nil {
				b.put(outEnv, s, v0)
			}
		default:
			if v := b.widest(v0, v1); v != nil {
				b.put(outEnv, s, v)
				continue
			}
			b.put(outEnv, s, b.selectValue(guard, v0, v1))
		}
	}
	b.now = flow{paths: savedPaths, env: outEnv}
	return true
}

// selectValue constructs a joined value guarded by cond without adding cond to
// data-flow dependencies (v.Deps holds only thenVal and elseVal).
func (w *state) selectValue(cond, thenVal, elseVal *graph.Value) *graph.Value {
	v := w.joined([]*graph.Value{thenVal, elseVal})
	w.about[v] = about{guarded: &guarded{cond: cond, thenVal: thenVal, elseVal: elseVal}}
	w.guards[v] = cond
	return v
}

// impliedBy checks whether learning guard == truth on path p uniquely
// determines the condition of a guarded value referenced by guard.
func (w *state) impliedBy(p *path, guard *graph.Value, truth bool) (cond *graph.Value, is, ok bool) {
	c := w.guardedCond(p, guard, 0)
	if c == nil {
		return nil, false, false
	}
	tTrue, kTrue := (truths{w, p, map[*graph.Value]answered{c: {true, true}}}).of(guard)
	tFalse, kFalse := (truths{w, p, map[*graph.Value]answered{c: {false, true}}}).of(guard)
	trueFits := !kTrue || tTrue == truth
	falseFits := !kFalse || tFalse == truth
	switch {
	case trueFits && !falseFits:
		return c, true, true
	case falseFits && !trueFits:
		return c, false, true
	}
	return nil, false, false
}

// guardedCond returns the guard condition of a guarded value directly used in v
// (or in a unary/binary expression or type comparison over v).
func (w *state) guardedCond(p *path, v *graph.Value, depth int) *graph.Value {
	if v == nil || depth > 4 {
		return nil
	}
	v = w.on(p, v)
	if v == nil {
		return nil
	}
	if g := w.about[v].guarded; g != nil {
		return g.cond
	}
	if of := w.about[v].verdict; of != nil && of.subject != nil {
		if c := w.guardedCond(p, of.subject, depth+1); c != nil {
			return c
		}
	}
	if v.Kind == expressionKind {
		for _, a := range v.Args {
			if c := w.guardedCond(p, a, depth+1); c != nil {
				return c
			}
		}
	}
	return nil
}
