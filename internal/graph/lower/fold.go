package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// guarded is a value chosen by a pure branch condition without splitting paths.
// On any path where cond is known true it resolves to thenVal; where known
// false it resolves to elseVal.
type guarded struct {
	cond    *graph.Value
	thenVal *graph.Value
	elseVal *graph.Value
}

// isDoubleValue reports whether v is, represents, or joins a test double.
func (w *ways) isDoubleValue(v *graph.Value) bool {
	return v != nil && (v.Double || w.mayDouble[v] || w.about[v].answers || w.about[v].double != nil)
}

// peekIdentity resolves n without recording assumptions on w.relies.
func (w *state) peekIdentity(n syntax.Node) resolve.Identity {
	m := w.meanings
	if r, ok := m.(relying); ok {
		m = r.meanings
	}
	return m.Identity(n)
}

// peekSlot looks up an existing slot for b without allocating into memory.
func (w *scope) peekSlot(b resolve.Binding) *slot {
	return w.slots[slot{frame: w.owner(b), name: b}]
}

// canFoldArms reports whether arms is a simple 1- or 2-way branch whose bodies
// only select and assign proven-safe local values (literals, already-bound
// local names, and pure list/tuple literals) without calls, checks, exits,
// loops, closures, member accesses, globals, doubles, or potentially failing
// operations. Completely side-effect-free (no assumptions or slot allocations).
func (b *branching) canFoldArms(arms []syntax.Node) bool {
	if !b.now.live() || b.subject != nil || b.n.Has(syntax.IsBreakable) || b.n.Label() != "" {
		return false
	}
	if b.frame == nil || b.frame == b.globals || b.frame.shared || !b.frame.function.Valid() {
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
	arm0Assigned := map[string]bool{}
	if !b.canFoldBody(arms[0].One(syntax.PartBody), arm0Assigned) {
		return false
	}
	arm1Assigned := map[string]bool{}
	if len(arms) == 2 {
		if !b.canFoldBody(arms[1].One(syntax.PartBody), arm1Assigned) {
			return false
		}
	}
	// Every variable assigned in only one arm must already be bound in the
	// post-guard environment so folding never masks an unbound variable.
	for name := range arm0Assigned {
		if !arm1Assigned[name] && !b.isLocalBound(name) {
			return false
		}
	}
	for name := range arm1Assigned {
		if !arm0Assigned[name] && !b.isLocalBound(name) {
			return false
		}
	}
	return true
}

func (b *branching) isLocalBound(name string) bool {
	s := b.peekSlot(resolve.Binding{Scope: b.frame.function, Name: name})
	return s != nil && b.now.env.get(s) != nil
}

func (b *branching) canFoldBody(n syntax.Node, assigned map[string]bool) bool {
	if !n.Valid() {
		return true
	}
	switch n.Kind() {
	case syntax.Block:
		for _, item := range n.All(syntax.PartItems) {
			if !b.canFoldBody(item, assigned) {
				return false
			}
		}
		return true
	case syntax.Binding:
		if n.Attr(syntax.AttrForm) != "" || len(n.Ops()) > 0 {
			return false
		}
		for _, val := range n.All(syntax.PartValues) {
			if !b.canFoldExpr(val, assigned) {
				return false
			}
		}
		if !b.canFoldExpr(n.One(syntax.PartValue), assigned) {
			return false
		}
		for _, t := range n.All(syntax.PartTargets) {
			if !b.canFoldTarget(t) {
				return false
			}
			assigned[t.Name()] = true
		}
		return true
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
		if !b.canFoldExpr(arms[0].One(syntax.PartTest), assigned) {
			return false
		}
		if len(arms) == 2 {
			a1 := arms[1]
			if a1.Has(syntax.IsFalls) || a1.One(syntax.PartTest).Valid() || len(a1.All(syntax.PartPatterns)) > 0 || !leftOut(a1) {
				return false
			}
		}
		var nested [2]map[string]bool
		for i, arm := range arms {
			armAssigned := map[string]bool{}
			for k := range assigned {
				armAssigned[k] = true
			}
			if !b.canFoldBody(arm.One(syntax.PartBody), armAssigned) {
				return false
			}
			nested[i] = armAssigned
		}
		for name := range nested[0] {
			if assigned[name] {
				continue
			}
			if (len(arms) < 2 || !nested[1][name]) && !b.isLocalBound(name) {
				return false
			}
			if len(arms) == 2 && nested[1][name] {
				assigned[name] = true
			}
		}
		for name := range nested[1] {
			if !assigned[name] && !nested[0][name] && !b.isLocalBound(name) {
				return false
			}
		}
		return true
	default:
		return b.canFoldExpr(n, assigned)
	}
}

// canFoldTarget permits only proven-safe local variables of the current
// unshared activation without allocating slots or recording assumptions.
func (b *branching) canFoldTarget(t syntax.Node) bool {
	if t.Kind() != syntax.Name {
		return false
	}
	id := b.peekIdentity(t)
	if !id.Binding.Scope.Valid() || id.Binding.Scope != b.frame.function {
		return false
	}
	if s := b.peekSlot(id.Binding); s != nil {
		if s.ofLoss || s.losses != nil {
			return false
		}
		if cur := b.now.env.get(s); cur != nil {
			if b.isDoubleValue(cur) || b.about[cur].address != nil {
				return false
			}
		}
	}
	return true
}

func (b *branching) canFoldExpr(n syntax.Node, assigned map[string]bool) bool {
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
		id := b.peekIdentity(n)
		if !id.Binding.Scope.Valid() || id.Binding.Scope != b.frame.function {
			return false
		}
		if assigned[n.Name()] {
			return true
		}
		s := b.peekSlot(id.Binding)
		if s == nil || s.ofLoss || s.losses != nil {
			return false
		}
		v := b.now.env.get(s)
		if v == nil || b.isDoubleValue(v) || b.about[v].address != nil {
			return false
		}
		return true
	case syntax.Collection:
		// Only sequence literals (list/tuple) without spread; map/set literals
		// can invoke user-defined hashing or fail on unhashable keys.
		form := n.Attr(syntax.AttrForm)
		if form != "list" && form != "tuple" {
			return false
		}
		for _, e := range n.All(syntax.PartEntries) {
			if e.Attr(syntax.AttrSpread) != "" {
				return false
			}
			if e.Kind() == syntax.Entry {
				if e.One(syntax.PartKey).Valid() || !b.canFoldExpr(e.One(syntax.PartValue), assigned) {
					return false
				}
			} else if !b.canFoldExpr(e, assigned) {
				return false
			}
		}
		return true
	case syntax.Branch:
		return b.canFoldBody(n, assigned)
	default:
		return false
	}
}

// maxVerdictWalk caps the iterative DAG walk in hasVerdictChecks so shared
// expression DAGs stay bounded and fail closed (skipping folding) on exhaustion.
const maxVerdictWalk = 64

// hasVerdictChecks reports whether v (or any composed operand reachable from v)
// carries check verdicts whose failing arm must be recorded by split.
func (w *state) hasVerdictChecks(v *graph.Value) bool {
	if v == nil {
		return false
	}
	stack := []*graph.Value{v}
	seen := map[*graph.Value]bool{}
	steps := 0
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == nil || seen[cur] {
			continue
		}
		seen[cur] = true
		steps++
		if steps > maxVerdictWalk {
			return true
		}
		if of, _ := w.verdict(cur); of != nil && len(of.checks) > 0 {
			return true
		}
		if composed(cur) {
			stack = append(stack, cur.Args[1], cur.Args[0])
		}
	}
	return false
}

// tryFold lowers a proven-safe pure value-selecting branch once without
// splitting paths or speculative rollback. All eligibility checks run before
// either arm is evaluated, and lowering starts from the post-guard environment.
func (b *branching) tryFold(arms []syntax.Node, guard *graph.Value) bool {
	if !b.now.live() || guard == nil || b.dependsOnEnd(guard) {
		return false
	}
	if b.hasVerdictChecks(guard) {
		return false
	}
	if len(arms) == 1 && (chooser{b.walker}).onlyOutput(arms[0]) {
		return false
	}
	// Only fold when guard is actually undecided on at least one live path;
	// check this before canFoldArms so known-taken/untaken branches do not probe.
	anyOpen := false
	for i := range b.now.paths {
		if _, known := b.truth(&b.now.paths[i], guard); !known {
			anyOpen = true
			break
		}
	}
	if !anyOpen || !b.canFoldArms(arms) {
		return false
	}

	// Start both arms from the post-guard environment so any effects or bindings
	// produced while evaluating guard are preserved.
	afterGuard := b.now.env
	savedPaths := b.now.paths

	// Lower then-arm inside sometimes() so conditional writes do not mark prior
	// values Killed.
	b.now = flow{paths: slices.Clone(savedPaths), env: afterGuard.push()}
	b.sometimes(func() {
		if thenVal := b.eval(arms[0].One(syntax.PartBody)); thenVal != nil {
			b.set(b.result, thenVal)
		}
	})
	thenFlow := b.now

	// Lower else-arm (or keep post-guard env when there is no else).
	elseFlow := flow{paths: slices.Clone(savedPaths), env: afterGuard.push()}
	if len(arms) == 2 {
		b.now = elseFlow
		b.sometimes(func() {
			if elseVal := b.eval(arms[1].One(syntax.PartBody)); elseVal != nil {
				b.set(b.result, elseVal)
			}
		})
		elseFlow = b.now
	}

	outEnv := afterGuard.push()
	for _, s := range changedSlots(afterGuard, []flow{thenFlow, elseFlow}) {
		v0, u0 := thenFlow.env.get(s), thenFlow.env.unset(s)
		v1, u1 := elseFlow.env.get(s), elseFlow.env.unset(s)
		switch {
		case u0 && u1:
		case u0:
			b.put(outEnv, s, v1)
		case u1:
			b.put(outEnv, s, v0)
		case v0 == v1:
			if v0 != afterGuard.get(s) || s.losses != nil {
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

// impliedByPair computes once whether learning guard == true or guard == false
// on path p uniquely determines the condition of a guarded value in guard.
func (w *state) impliedByPair(p *path, guard *graph.Value) (cond *graph.Value, onTrue, hasTrue, onFalse, hasFalse bool) {
	c := w.guardedCond(p, guard, 0)
	if c == nil {
		return nil, false, false, false, false
	}
	tTrue, kTrue := w.newTruths(p, map[*graph.Value]bool{c: true}).of(guard)
	tFalse, kFalse := w.newTruths(p, map[*graph.Value]bool{c: false}).of(guard)
	pick := func(want bool) (is, ok bool) {
		trueFits := !kTrue || tTrue == want
		falseFits := !kFalse || tFalse == want
		switch {
		case trueFits && !falseFits:
			return true, true
		case falseFits && !trueFits:
			return false, true
		}
		return false, false
	}
	onTrue, hasTrue = pick(true)
	onFalse, hasFalse = pick(false)
	return c, onTrue, hasTrue, onFalse, hasFalse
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
