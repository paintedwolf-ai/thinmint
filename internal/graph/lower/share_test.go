package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestSharePropagatesThroughCyclesAndSelfCallExclusions(t *testing.T) {
	opParent := &graph.Operation{Span: graph.Span{Start: 10, End: 20}}
	resParent := &graph.Value{Origin: opParent}
	opParent.Results = []*graph.Value{resParent}

	// Cyclic value dependency: a <-> b, with b depending on resParent.
	a := &graph.Value{}
	b := &graph.Value{Deps: []*graph.Value{a, resParent}}
	a.Deps = []*graph.Value{b}

	parent := &graph.Test{
		Name:       "parent",
		Values:     []*graph.Value{resParent},
		Operations: []*graph.Operation{opParent},
		Paths:      []*graph.Path{{Operations: []*graph.Operation{opParent}}},
	}

	alwaysCheck := &graph.Check{Span: graph.Span{Start: 30, End: 40}, Operands: []*graph.Value{a}}
	maybeCheck := &graph.Check{Span: graph.Span{Start: 50, End: 60}, Controls: []*graph.Value{b}}
	childAlways := &graph.Test{
		Name:   "childAlways",
		Values: []*graph.Value{a, b},
		Checks: []*graph.Check{alwaysCheck},
		Paths:  []*graph.Path{{Checks: []*graph.Check{alwaysCheck}}},
	}
	// Unknown with Call == opParent must not be attributed back to opParent,
	// while an unknown without Call == opParent must propagate to parent.
	selfCallUnknown := &graph.Unknown{Reason: "self-call", Call: opParent, MayCheck: true, Reach: []*graph.Value{a}}
	otherUnknown := &graph.Unknown{Reason: "other-may-check", MayCheck: true, Reach: []*graph.Value{b}}
	childMaybe := &graph.Test{
		Name:     "childMaybe",
		Values:   []*graph.Value{a, b},
		Checks:   []*graph.Check{maybeCheck},
		Unknowns: []*graph.Unknown{selfCallUnknown, otherUnknown},
		Paths:    []*graph.Path{{Checks: []*graph.Check{maybeCheck}}},
	}

	share([]*graph.Test{parent, childAlways, childMaybe}, map[*graph.Test]bool{childMaybe: true})

	if !slices.Contains(parent.Elsewhere, alwaysCheck) {
		t.Fatalf("expected parent.Elsewhere to contain alwaysCheck reached through cycle")
	}
	if slices.Contains(parent.Elsewhere, maybeCheck) {
		t.Fatalf("expected maybeCheck to record an unknown rather than parent.Elsewhere")
	}
	var sawMaybe, sawOther, sawSelf bool
	for _, u := range parent.Unknowns {
		switch u.Reason {
		case "a check in another test that may not run":
			sawMaybe = true
		case "other-may-check":
			sawOther = true
		case "self-call":
			sawSelf = true
		}
	}
	if !sawMaybe || !sawOther {
		t.Fatalf("expected maybeCheck (%v) and otherUnknown (%v) to propagate to parent", sawMaybe, sawOther)
	}
	if sawSelf {
		t.Fatalf("unknown with Call == opParent should not propagate through opParent")
	}
}

func TestShareSharedDAGScalesWithManyChecksAndUnknowns(t *testing.T) {
	const (
		depth    = 600
		checksN  = 400
		unknownN = 400
	)
	opParent := &graph.Operation{Span: graph.Span{Start: 1, End: 5}}
	root := &graph.Value{Origin: opParent}
	opParent.Results = []*graph.Value{root}

	// Build a shared diamond DAG where every layer depends on both nodes of the
	// previous layer, so naive tree traversal would be exponential and per-check
	// rescans would be O((checksN + unknownN) * depth).
	vals := make([]*graph.Value, 0, 2*depth+1)
	vals = append(vals, root)
	left, right := root, root
	for range depth {
		nextL := &graph.Value{Deps: []*graph.Value{left, right}}
		nextR := &graph.Value{Deps: []*graph.Value{left, right}}
		vals = append(vals, nextL, nextR)
		left, right = nextL, nextR
	}

	parent := &graph.Test{
		Name:       "parent",
		Values:     []*graph.Value{root},
		Operations: []*graph.Operation{opParent},
		Paths:      []*graph.Path{{Operations: []*graph.Operation{opParent}}},
	}

	checks := make([]*graph.Check, checksN)
	for i := range checksN {
		checks[i] = &graph.Check{Span: graph.Span{Start: 100 + i, End: 101 + i}, Operands: []*graph.Value{left, right}}
	}
	unknowns := make([]*graph.Unknown, unknownN)
	for i := range unknownN {
		unknowns[i] = &graph.Unknown{
			Reason:   "shared-dag-unknown",
			Site:     graph.Span{Start: 1000 + i, End: 1001 + i},
			MayCheck: true,
			Reach:    vals[len(vals)-200:],
		}
	}
	child := &graph.Test{
		Name:     "child",
		Values:   vals[1:],
		Checks:   checks,
		Unknowns: unknowns,
		Paths:    []*graph.Path{{Checks: checks}},
	}

	share([]*graph.Test{parent, child}, nil)

	if len(parent.Elsewhere) != checksN {
		t.Fatalf("got %d parent.Elsewhere checks, want %d", len(parent.Elsewhere), checksN)
	}
	if !slices.Contains(child.Operations, opParent) {
		t.Fatalf("expected child to borrow opParent")
	}
	if len(parent.Unknowns) == 0 {
		t.Fatalf("expected shared-dag unknowns to propagate to parent")
	}
}

func TestShareSparseWideFamilyAndDifferentOpUnknown(t *testing.T) {
	// Sparse wide family: 300 disconnected subtests with local ops, plus one
	// shared pair where child shares opA with parent and has an unknown
	// reaching a different parent operation opB (not borrowed by child).
	opA := &graph.Operation{Span: graph.Span{Start: 1, End: 2}}
	resA := &graph.Value{Origin: opA}
	opA.Results = []*graph.Value{resA}

	opB := &graph.Operation{Span: graph.Span{Start: 3, End: 4}}
	resB := &graph.Value{Origin: opB}
	opB.Results = []*graph.Value{resB}

	parent := &graph.Test{
		Name:       "parent",
		Values:     []*graph.Value{resA, resB},
		Operations: []*graph.Operation{opA, opB},
		Paths:      []*graph.Path{{Operations: []*graph.Operation{opA, opB}}},
	}

	childCheck := &graph.Check{Span: graph.Span{Start: 10, End: 11}, Operands: []*graph.Value{resA}}
	childUnk := &graph.Unknown{Reason: "cross-op-unknown", Site: graph.Span{Start: 12, End: 13}, MayCheck: true, Reach: []*graph.Value{resB}}
	child := &graph.Test{
		Name:     "child",
		Checks:   []*graph.Check{childCheck},
		Unknowns: []*graph.Unknown{childUnk},
		Paths:    []*graph.Path{{Checks: []*graph.Check{childCheck}}},
	}

	skippedCheck := &graph.Check{Span: graph.Span{Start: 14, End: 15}, Operands: []*graph.Value{resA}}
	skippedChild := &graph.Test{
		Name:    "skippedChild",
		Skipped: true,
		Checks:  []*graph.Check{skippedCheck},
		Paths:   []*graph.Path{{Checks: []*graph.Check{skippedCheck}}},
	}

	family := make([]*graph.Test, 0, 303)
	family = append(family, parent, child, skippedChild)
	for i := range 300 {
		localOp := &graph.Operation{Span: graph.Span{Start: 100 + i, End: 101 + i}}
		localVal := &graph.Value{Origin: localOp}
		localOp.Results = []*graph.Value{localVal}
		localChk := &graph.Check{Span: graph.Span{Start: 1000 + i, End: 1001 + i}, Operands: []*graph.Value{localVal}}
		family = append(family, &graph.Test{
			Name:       "isolated",
			Values:     []*graph.Value{localVal},
			Operations: []*graph.Operation{localOp},
			Checks:     []*graph.Check{localChk},
			Paths:      []*graph.Path{{Operations: []*graph.Operation{localOp}, Checks: []*graph.Check{localChk}}},
		})
	}

	share(family, nil)

	if !slices.Equal(parent.Elsewhere, []*graph.Check{childCheck}) {
		t.Fatalf("got parent.Elsewhere=%v, want [%v] (skippedChild must not be added)", parent.Elsewhere, childCheck)
	}
	var sawCrossOp bool
	for _, u := range parent.Unknowns {
		if u.Reason == "cross-op-unknown" {
			sawCrossOp = true
		}
	}
	if !sawCrossOp {
		t.Fatalf("expected cross-op-unknown reaching opB to propagate to parent via shared opA")
	}
	for _, iso := range family[3:] {
		if len(iso.Elsewhere) != 0 || len(iso.Unknowns) != 0 {
			t.Fatalf("isolated test should remain untouched, got elsewhere=%d unknowns=%d", len(iso.Elsewhere), len(iso.Unknowns))
		}
	}
}

func TestShareDenseFamilyRespectsWorkBudgetAndPreservesUncertainty(t *testing.T) {
	buildDense := func() (*graph.Test, *graph.Test, []*graph.Check) {
		const (
			opsN   = 60
			layers = 40
			chksN  = 30
		)
		ops := make([]*graph.Operation, opsN)
		roots := make([]*graph.Value, opsN)
		for i := range opsN {
			op := &graph.Operation{Span: graph.Span{Start: i + 1, End: i + 2}}
			v := &graph.Value{Origin: op}
			op.Results = []*graph.Value{v}
			ops[i], roots[i] = op, v
		}
		// All ops feed into a shared layered DAG read by every check in child.
		cur := &graph.Value{Deps: roots}
		childVals := []*graph.Value{cur}
		for range layers {
			next := &graph.Value{Deps: []*graph.Value{cur, cur}}
			childVals = append(childVals, next)
			cur = next
		}
		checks := make([]*graph.Check, chksN)
		for i := range chksN {
			checks[i] = &graph.Check{Span: graph.Span{Start: 1000 + i, End: 1001 + i}, Operands: []*graph.Value{cur}}
		}
		parent := &graph.Test{
			Name:       "parent",
			Values:     roots,
			Operations: ops,
			Paths:      []*graph.Path{{Operations: ops}},
		}
		child := &graph.Test{
			Name:   "child",
			Values: childVals,
			Checks: checks,
			Paths:  []*graph.Path{{Checks: checks}},
		}
		return parent, child, checks
	}

	// Control: sufficient budget completes cleanly with exact Elsewhere and no limit.
	pFull, cFull, checksFull := buildDense()
	shareWithBudget([]*graph.Test{pFull, cFull}, nil, maxWork)
	if len(pFull.Elsewhere) != len(checksFull) {
		t.Fatalf("full budget: got %d Elsewhere, want %d", len(pFull.Elsewhere), len(checksFull))
	}
	if slices.Contains(pFull.Cost.Limits, workLimit) {
		t.Fatalf("full budget unexpectedly hit work limit: %v", pFull.Cost.Limits)
	}

	// Exhaustion: tight budget stops boundedly, records at most one workLimit
	// unknown per affected test, and sets ReasonSites[workLimit] to an operation span.
	pLim, cLim, _ := buildDense()
	shareWithBudget([]*graph.Test{pLim, cLim}, nil, 50)
	if !slices.Contains(pLim.Cost.Limits, workLimit) || !slices.Contains(pLim.Reasons, workLimit) {
		t.Fatalf("tight budget: expected work limit on parent, got limits=%v reasons=%v", pLim.Cost.Limits, pLim.Reasons)
	}
	site, hasSite := pLim.ReasonSites[workLimit]
	if !hasSite || site.Start == 0 {
		t.Fatalf("tight budget: expected ReasonSites[%q] to point to an operation span, got %+v", workLimit, pLim.ReasonSites)
	}
	workUnknowns := 0
	for _, u := range pLim.Unknowns {
		if u.Reason == workLimit {
			workUnknowns++
			if !u.MayCheck || len(u.Reach) == 0 || u.Site != site {
				t.Fatalf("tight budget: unexpected workLimit unknown %+v (site=%+v)", u, site)
			}
		}
	}
	if workUnknowns != 1 {
		t.Fatalf("tight budget: got %d workLimit unknowns on parent, want 1", workUnknowns)
	}
}

func TestShareSkipsLocalOnlyOpsInSharedSubtests(t *testing.T) {
	// 64 subtests share one parent setup op, while each subtest also has 40
	// local-only operations and local-only MayCheck unknowns. Local-only ops
	// never reached by another test's unknown must not be walked or charged.
	setupOp := &graph.Operation{Span: graph.Span{Start: 1, End: 2}}
	setupVal := &graph.Value{Origin: setupOp}
	setupOp.Results = []*graph.Value{setupVal}

	parent := &graph.Test{
		Name:       "parent",
		Values:     []*graph.Value{setupVal},
		Operations: []*graph.Operation{setupOp},
		Paths:      []*graph.Path{{Operations: []*graph.Operation{setupOp}}},
	}

	const subN, localOpsN = 64, 40
	family := make([]*graph.Test, 0, subN+1)
	family = append(family, parent)
	for i := range subN {
		var vals []*graph.Value
		var ops []*graph.Operation
		var chks []*graph.Check
		var unks []*graph.Unknown
		// One check on the shared parent setup.
		sharedChk := &graph.Check{Span: graph.Span{Start: 100 + i, End: 101 + i}, Operands: []*graph.Value{setupVal}}
		chks = append(chks, sharedChk)
		// Many local-only operations with local checks and local MayCheck unknowns.
		var prev *graph.Value
		for j := range localOpsN {
			op := &graph.Operation{Span: graph.Span{Start: 1000 + i*100 + j, End: 1001 + i*100 + j}}
			v := &graph.Value{Origin: op}
			if prev != nil {
				v.Deps = []*graph.Value{prev}
			}
			op.Results = []*graph.Value{v}
			vals = append(vals, v)
			ops = append(ops, op)
			chks = append(chks, &graph.Check{Span: op.Span, Operands: []*graph.Value{v}})
			unks = append(unks, &graph.Unknown{Reason: "local-unknown", Site: op.Span, MayCheck: true, Reach: []*graph.Value{v}})
			prev = v
		}
		family = append(family, &graph.Test{
			Name:       "subtest",
			Values:     vals,
			Operations: ops,
			Checks:     chks,
			Unknowns:   unks,
			Paths:      []*graph.Path{{Operations: ops, Checks: chks}},
		})
	}

	// With local-only ops skipped, only setupOp (64 checks) is walked (~130 steps),
	// well under a 2,000-step budget; walking local-only ops would exceed 50,000 steps.
	shareWithBudget(family, nil, 2000)
	if len(parent.Elsewhere) != subN {
		t.Fatalf("got %d parent.Elsewhere checks, want %d", len(parent.Elsewhere), subN)
	}
	if slices.Contains(parent.Cost.Limits, workLimit) {
		t.Fatalf("unexpected work limit when only one setup op is shared: work=%d limits=%v", parent.Cost.Work, parent.Cost.Limits)
	}
}
