package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestParsedCallFlowEndpointsAndClosureAgreement(t *testing.T) {
	src := `
def format_value(v):
    return str(v)

def test_flow_endpoints():
    svc = Service()
    arg = 7
    res = svc.compute(arg)
    out = format_value(res)
    unrelated = 99
    assert out == "7"
`
	a, test := traceTest(t, "test_flow_endpoints.py", src)

	var svc, arg, res, out, unrelated *graph.Value
	for _, v := range test.Values {
		switch {
		case v.Kind == "call" && v.Name == "Service":
			svc = v
		case v.Kind == "number" && v.Raw == "7":
			arg = v
		case v.Kind == "call" && v.Name == "svc.compute":
			res = v
		case v.Kind == "call" && v.Name == "format_value":
			out = v
		case v.Kind == "number" && v.Raw == "99":
			unrelated = v
		}
	}
	if svc == nil || arg == nil || res == nil || out == nil || unrelated == nil {
		t.Fatalf("missing parsed values: svc=%v arg=%v res=%v out=%v unrelated=%v", svc, arg, res, out, unrelated)
	}

	// Assert explicit expected flows_to / input_to relations on the 5-value graph.
	wantFlows := []struct {
		from, to *graph.Value
		want     query.Truth
	}{
		{svc, svc, query.True},
		{arg, arg, query.True},
		{res, res, query.True},
		{out, out, query.True},
		{unrelated, unrelated, query.True},
		{svc, res, query.Unknown}, // only through unresolved svc.compute
		{arg, res, query.Unknown}, // only through unresolved svc.compute
		{svc, out, query.Unknown}, // only through unresolved svc.compute
		{arg, out, query.Unknown}, // only through unresolved svc.compute
		{res, out, query.True},
		{unrelated, res, query.False},
		{unrelated, out, query.False},
		{out, res, query.False},
		{res, svc, query.False},
		{res, arg, query.False},
	}
	for _, tc := range wantFlows {
		if got := a.fact("flows_to", []any{a.wrap(tc.from), a.wrap(tc.to)}); got != tc.want {
			t.Fatalf("flows_to(%s, %s) = %s, want %s", tc.from.Raw, tc.to.Raw, got, tc.want)
		}
	}
	// Being read by the unresolved call is certain even when influence is not.
	if got := a.fact("input_to", []any{a.wrap(arg), a.wrap(out)}); got != query.True {
		t.Fatalf("input_to(arg, out) = %s, want True", got)
	}
	if got := a.fact("input_to", []any{a.wrap(unrelated), a.wrap(out)}); got != query.False {
		t.Fatalf("input_to(unrelated, out) = %s, want False", got)
	}
}

func TestParsedUnresolvedCallFlowAndUnknownReach(t *testing.T) {
	src := `
from away import compute, unknown_consumer

def test_unresolved_consumer():
    seed = 7
    res = compute(seed)
    unknown_consumer(res)
    derived = res + 1
    unrelated = 99
    assert derived == 8
`
	a, test := traceTest(t, "test_unresolved_consumer.py", src)

	var res, derived, unrelated *graph.Value
	for _, v := range test.Values {
		switch {
		case v.Kind == "call" && v.Name == "compute":
			res = v
		case v.Kind == "expression" && v.Name == "+":
			derived = v
		case v.Kind == "number" && v.Raw == "99":
			unrelated = v
		}
	}
	if res == nil || derived == nil || unrelated == nil {
		t.Fatalf("missing parsed values: res=%v derived=%v unrelated=%v", res, derived, unrelated)
	}
	var callUnknown *graph.Unknown
	for _, u := range test.Unknowns {
		if u.Extent == graph.CallExtent && u.Call != nil && u.Call.Name != "compute" {
			callUnknown = u
			break
		}
	}
	if callUnknown == nil {
		t.Fatalf("expected CallExtent unknown for unknown_consumer, got %+v", test.Unknowns)
	}
	un := a.wrap(callUnknown)
	if got := a.fact("unknown_extent", []any{un, "call"}); got != query.True {
		t.Fatalf("unknown_extent(callUnknown, call) = %s, want True", got)
	}
	if got := a.fact("unknown_reaches", []any{un, a.wrap(res)}); got != query.True {
		t.Fatalf("unknown_reaches(callUnknown, res) = %s, want True", got)
	}
	if got := a.fact("unknown_reaches", []any{un, a.wrap(derived)}); got != query.True {
		t.Fatalf("unknown_reaches(callUnknown, derived) = %s, want True", got)
	}
	if got := a.fact("unknown_reaches", []any{un, a.wrap(unrelated)}); got != query.False {
		t.Fatalf("unknown_reaches(callUnknown, unrelated) = %s, want False", got)
	}
}

func TestFlowsToAndUnknownEntities(t *testing.T) {
	v1 := &graph.Value{Kind: "call", Name: "f", Raw: "f(1)"}
	v2 := &graph.Value{Kind: "op", Name: "+", Raw: "x + 1", Deps: []*graph.Value{v1}}
	v3 := &graph.Value{Kind: "op", Name: "*", Raw: "y * 2", Deps: []*graph.Value{v2}}
	unrelated := &graph.Value{Kind: "number", Raw: "42"}
	unknownMid := &graph.Value{Kind: "ident", Name: "u", Unknown: true}
	afterUnknown := &graph.Value{Kind: "op", Name: "+", Raw: "u + 1", Deps: []*graph.Value{unknownMid}}

	uCall := &graph.Unknown{Reason: "unmodeled call", Extent: graph.CallExtent, Reach: []*graph.Value{v1}}
	uConstruct := &graph.Unknown{Reason: "dynamic loop", Extent: graph.ConstructExtent}
	uDecl := &graph.Unknown{Reason: "parse error", Extent: graph.DeclarationExtent}
	test := &graph.Test{
		Name:     "test_flow",
		Lang:     "py",
		Values:   []*graph.Value{v1, v2, v3, unrelated, unknownMid, afterUnknown},
		Unknowns: []*graph.Unknown{uCall, uConstruct, uDecl},
	}

	a := newArena()
	tn := a.wrap(test)
	if len(tn.Fields["unknowns"].([]*node)) != 3 {
		t.Fatalf("expected 3 unknown nodes on Test, got %d", len(tn.Fields["unknowns"].([]*node)))
	}

	// flows_to transitive closure: positive, negative, and unknown intermediate.
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(v3)}); got != query.True {
		t.Fatalf("expected flows_to(v1, v3) == True, got %s", got)
	}
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(unrelated)}); got != query.False {
		t.Fatalf("expected flows_to(v1, unrelated) == False, got %s", got)
	}
	if got := a.fact("input_to", []any{a.wrap(v1), a.wrap(afterUnknown)}); got != query.Unknown {
		t.Fatalf("input_to(v1, afterUnknown) = %s, want Unknown", got)
	}
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(afterUnknown)}); got != query.Unknown {
		t.Fatalf("expected flows_to(v1, afterUnknown) == Unknown, got %s", got)
	}

	// flows_to bound exhaustion (>4096 nodes) must return Unknown, not False.
	head := &graph.Value{Kind: "ident", Name: "n0"}
	cur := head
	for i := 0; i < 4100; i++ {
		cur = &graph.Value{Kind: "op", Name: "+", Deps: []*graph.Value{cur}}
	}
	longTest := &graph.Test{Name: "test_long_flow", Lang: "py", Values: []*graph.Value{cur}}
	la := newArena()
	la.wrap(longTest)
	if got := la.fact("flows_to", []any{la.wrap(head), la.wrap(cur)}); got != query.Unknown {
		t.Fatalf("expected flows_to over 4100-node chain == Unknown, got %s", got)
	}

	// Unknown extent and reach: direct, transitive, unrelated, unknown intermediate, and wide extents.
	unodes := tn.Fields["unknowns"].([]*node)
	unCall, unConstruct, unDecl := unodes[0], unodes[1], unodes[2]
	if got := a.fact("unknown_extent", []any{unCall, "call"}); got != query.True {
		t.Fatalf("expected unknown_extent(uCall, call) == True, got %s", got)
	}
	if got := a.fact("unknown_extent", []any{unConstruct, "construct"}); got != query.True {
		t.Fatalf("expected unknown_extent(uConstruct, construct) == True, got %s", got)
	}
	if got := a.fact("unknown_extent", []any{unDecl, "declaration"}); got != query.True {
		t.Fatalf("expected unknown_extent(uDecl, declaration) == True, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unCall, a.wrap(v3)}); got != query.True {
		t.Fatalf("expected unknown_reaches(uCall, v3) == True, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unCall, a.wrap(unrelated)}); got != query.False {
		t.Fatalf("expected unknown_reaches(uCall, unrelated) == False, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unCall, a.wrap(afterUnknown)}); got != query.Unknown {
		t.Fatalf("expected unknown_reaches(uCall, afterUnknown) == Unknown, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unConstruct, a.wrap(unrelated)}); got != query.Unknown {
		t.Fatalf("expected unknown_reaches(uConstruct, unrelated) == Unknown, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unDecl, a.wrap(unrelated)}); got != query.Unknown {
		t.Fatalf("expected unknown_reaches(uDecl, unrelated) == Unknown, got %s", got)
	}
}

func TestUnknownReachUncertaintyAndSupportsSafety(t *testing.T) {
	// 1. Unresolved dependency on the unknown's own reach (mark walk):
	//    Supports must withhold (false), unknown_reaches must return Unknown,
	//    and facts attribution must NOT treat uncertain as a definite hit.
	unkReachDep := &graph.Value{Kind: "ident", Name: "u_reach", Unknown: true}
	reachedVal := &graph.Value{Kind: "op", Name: "+", Deps: []*graph.Value{unkReachDep}}
	knownTarget := &graph.Value{Kind: "call", Name: "known"}
	uMarkUnk := &graph.Unknown{Reason: "opaque call", Extent: graph.CallExtent, Reach: []*graph.Value{reachedVal}}
	tMark := &graph.Test{Name: "t_mark", Lang: "py", Values: []*graph.Value{unkReachDep, reachedVal, knownTarget}, Unknowns: []*graph.Unknown{uMarkUnk}}
	if tMark.Supports(knownTarget) {
		t.Fatal("Supports must not affirm a closed claim when unknown's reach has an unknown dependency")
	}
	if tMark.Reached(knownTarget) {
		t.Fatal("Reached must not report a definite hit for an uncertain mark traversal")
	}
	aMark := newArena()
	aMark.wrap(tMark)
	if got := aMark.fact("unknown_reaches", []any{aMark.wrap(uMarkUnk), aMark.wrap(knownTarget)}); got != query.Unknown {
		t.Fatalf("unknown_reaches with unknown mark dep = %s, want Unknown", got)
	}
	if valueAffectedByUnknown(aMark, knownTarget, uMarkUnk) {
		t.Fatal("facts attribution must not treat uncertain reach as a definite hit")
	}

	// 2. Unresolved dependency on the target (dep walk):
	unkTargetDep := &graph.Value{Kind: "ident", Name: "u_tgt", Unknown: true}
	targetWithUnk := &graph.Value{Kind: "op", Name: "+", Deps: []*graph.Value{unkTargetDep}}
	otherKnown := &graph.Value{Kind: "call", Name: "other"}
	uDepUnk := &graph.Unknown{Reason: "opaque call", Extent: graph.CallExtent, Reach: []*graph.Value{otherKnown}}
	tDep := &graph.Test{Name: "t_dep", Lang: "py", Values: []*graph.Value{unkTargetDep, targetWithUnk, otherKnown}, Unknowns: []*graph.Unknown{uDepUnk}}
	if tDep.Supports(targetWithUnk) {
		t.Fatal("Supports must not affirm a closed claim when target has an unknown dependency")
	}
	if !tDep.Supports(knownTarget) {
		t.Fatal("Supports must still hold for an independent known value")
	}
	aDep := newArena()
	aDep.wrap(tDep)
	if got := aDep.fact("unknown_reaches", []any{aDep.wrap(uDepUnk), aDep.wrap(targetWithUnk)}); got != query.Unknown {
		t.Fatalf("unknown_reaches with unknown target dep = %s, want Unknown", got)
	}
	if valueAffectedByUnknown(aDep, targetWithUnk, uDepUnk) {
		t.Fatal("facts attribution must not treat uncertain dep reach as a definite hit")
	}

	// 3. Exhausted 4096-node traversal in mark walk AND in dep walk:
	makeChain := func(n int) (*graph.Value, *graph.Value) {
		h := &graph.Value{Kind: "ident", Name: "n0"}
		c := h
		for i := 0; i < n; i++ {
			c = &graph.Value{Kind: "op", Name: "+", Deps: []*graph.Value{c}}
		}
		return h, c
	}
	_, longMarkTail := makeChain(4100)
	uLongMark := &graph.Unknown{Reason: "opaque call", Extent: graph.CallExtent, Reach: []*graph.Value{longMarkTail}}
	tLongMark := &graph.Test{Name: "t_long_mark", Lang: "py", Values: []*graph.Value{longMarkTail, knownTarget}, Unknowns: []*graph.Unknown{uLongMark}}
	if tLongMark.Supports(knownTarget) {
		t.Fatal("Supports must not affirm a closed claim when mark traversal exceeds 4096 nodes")
	}
	aLM := newArena()
	aLM.wrap(tLongMark)
	if got := aLM.fact("unknown_reaches", []any{aLM.wrap(uLongMark), aLM.wrap(knownTarget)}); got != query.Unknown {
		t.Fatalf("unknown_reaches with 4100-node mark walk = %s, want Unknown", got)
	}

	_, longDepTail := makeChain(4100)
	uLongDep := &graph.Unknown{Reason: "opaque call", Extent: graph.CallExtent, Reach: []*graph.Value{otherKnown}}
	tLongDep := &graph.Test{Name: "t_long_dep", Lang: "py", Values: []*graph.Value{longDepTail, otherKnown}, Unknowns: []*graph.Unknown{uLongDep}}
	if tLongDep.Supports(longDepTail) {
		t.Fatal("Supports must not affirm a closed claim when dep traversal exceeds 4096 nodes")
	}
	aLD := newArena()
	aLD.wrap(tLongDep)
	if got := aLD.fact("unknown_reaches", []any{aLD.wrap(uLongDep), aLD.wrap(longDepTail)}); got != query.Unknown {
		t.Fatalf("unknown_reaches with 4100-node dep walk = %s, want Unknown", got)
	}

	// 4. Definite hit dominates uncertainty across multiple unknowns.
	uDefinite := &graph.Unknown{Reason: "direct call", Extent: graph.CallExtent, Reach: []*graph.Value{knownTarget}}
	tMixed := &graph.Test{Name: "t_mixed", Lang: "py", Values: []*graph.Value{unkReachDep, reachedVal, knownTarget}, Unknowns: []*graph.Unknown{uMarkUnk, uDefinite}}
	r, unc := tMixed.ReachedState(knownTarget)
	if !r || unc {
		t.Fatalf("definite hit must dominate uncertainty: got reached=%v uncertain=%v", r, unc)
	}
	if tMixed.Supports(knownTarget) {
		t.Fatal("Supports must be false on definite hit")
	}

	// 5. Negation under Kleene three-valued logic (not: unknown_reaches) preserves Unknown
	//    on unresolved dependencies and 4100-node exhausted traversals, while evaluating to
	//    True for an independent known value and False on a definite hit.
	plan, err := query.Compile([]query.Source{{
		Name: "neg.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: X990
    title: probe not reached
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          exists:
            from: test.unknowns
            as: u
            where:
              fact: [unknown_reaches, u, item.subject]
    witness: source_span
    risk: probe
    advice: probe
`),
	}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	evalNotReached := func(gt *graph.Test, subj *graph.Value) query.Truth {
		t.Helper()
		gt.Checks = []*graph.Check{{Kind: "equal", Operands: []*graph.Value{subj}}}
		ar := newArena()
		tn := ar.wrap(gt)
		tr, err := plan.TraceRule("X990", "test", map[string]any{"test": tn}, ar.fact)
		if err != nil {
			t.Fatalf("%s: TraceRule failed: %v", gt.Name, err)
		}
		if tr.BudgetExhausted {
			t.Fatalf("%s: unexpected TraceRule budget exhaustion", gt.Name)
		}
		if len(tr.Bindings) != 1 {
			t.Fatalf("%s: expected 1 binding, got %d", gt.Name, len(tr.Bindings))
		}
		if tr.Bindings[0].BudgetExhausted {
			t.Fatalf("%s: unexpected binding budget exhaustion", gt.Name)
		}
		return tr.Bindings[0].Truth
	}
	if got := evalNotReached(tMark, knownTarget); got != query.Unknown {
		t.Fatalf("not(reached) with unknown mark dep = %s, want Unknown", got)
	}
	if got := evalNotReached(tDep, targetWithUnk); got != query.Unknown {
		t.Fatalf("not(reached) with unknown target dep = %s, want Unknown", got)
	}
	if got := evalNotReached(tDep, knownTarget); got != query.True {
		t.Fatalf("not(reached) with independent known value = %s, want True", got)
	}
	if got := evalNotReached(tLongMark, knownTarget); got != query.Unknown {
		t.Fatalf("not(reached) with 4100-node mark walk = %s, want Unknown", got)
	}
	if got := evalNotReached(tLongDep, longDepTail); got != query.Unknown {
		t.Fatalf("not(reached) with 4100-node dep walk = %s, want Unknown", got)
	}
	if got := evalNotReached(tMixed, knownTarget); got != query.False {
		t.Fatalf("not(reached) with definite hit = %s, want False", got)
	}

	// 6. Immutable literal is never reached even when unknown's reach is unknown or bounded.
	litVal := &graph.Value{Kind: "text", Raw: `"ok"`}
	if r, unc, bnd := uMarkUnk.ReachesDetail(litVal); r || unc || bnd {
		t.Fatalf("immutable literal must be unreached: got reached=%v uncertain=%v bounded=%v", r, unc, bnd)
	}
	if r, unc, bnd := uLongMark.ReachesDetail(litVal); r || unc || bnd {
		t.Fatalf("immutable literal must be unreached even on bounded mark: got reached=%v uncertain=%v bounded=%v", r, unc, bnd)
	}

	// 7. Operation observation-completeness causes distinguish inconclusive reach
	//    from traversal bound exhaustion without claiming definite contact.
	opUnk := &graph.Operation{Name: "compute", Production: true}
	opUnkRes := &graph.Value{Kind: "call", Name: "compute", Origin: opUnk}
	opUnk.Results = []*graph.Value{opUnkRes}
	tObsUnk := &graph.Test{
		Name:       "t_obs_unk",
		Lang:       "py",
		Operations: []*graph.Operation{opUnk},
		Values:     []*graph.Value{unkReachDep, reachedVal, opUnkRes},
		Unknowns:   []*graph.Unknown{uMarkUnk},
	}
	aObsUnk := newArena()
	aObsUnk.wrap(tObsUnk)
	unkNotes := attributeEntityUnknowns(aObsUnk, tObsUnk, inspectItem{kind: "Operation", raw: opUnk})
	var sawInconclusive bool
	for _, n := range unkNotes {
		if n.Reason == "opaque call" {
			t.Fatalf("inconclusive walk must not falsely claim definite contact: %+v", unkNotes)
		}
		if n.Reason == "inconclusive dependency reach (opaque call)" {
			sawInconclusive = true
		}
	}
	if !sawInconclusive {
		t.Fatalf("expected inconclusive dependency reach note on Operation, got %+v", unkNotes)
	}

	opBnd := &graph.Operation{Name: "compute", Production: true}
	opBndRes := &graph.Value{Kind: "call", Name: "compute", Origin: opBnd}
	opBnd.Results = []*graph.Value{opBndRes}
	tObsBnd := &graph.Test{
		Name:       "t_obs_bnd",
		Lang:       "py",
		Operations: []*graph.Operation{opBnd},
		Values:     []*graph.Value{longMarkTail, opBndRes},
		Unknowns:   []*graph.Unknown{uLongMark},
	}
	aObsBnd := newArena()
	aObsBnd.wrap(tObsBnd)
	bndNotes := attributeEntityUnknowns(aObsBnd, tObsBnd, inspectItem{kind: "Operation", raw: opBnd})
	var sawBound bool
	for _, n := range bndNotes {
		if n.Reason == "reach traversal bound exhausted" {
			sawBound = true
		}
	}
	if !sawBound {
		t.Fatalf("expected reach traversal bound exhausted note on Operation, got %+v", bndNotes)
	}
}

func TestFlowAndUnknownFactsClassifiedAndDocumented(t *testing.T) {
	r := Registry()
	if err := ValidateRegistryClasses(r); err != nil {
		t.Fatalf("ValidateRegistryClasses failed: %v", err)
	}
	for _, name := range []string{"flows_to", "unknown_extent", "unknown_reaches"} {
		meta, ok := r.FactDocs[name]
		if !ok {
			t.Fatalf("missing FactDocs for %q", name)
		}
		if meta.Class != FactClassPrimitive {
			t.Fatalf("fact %q class = %q, want %q", name, meta.Class, FactClassPrimitive)
		}
		if meta.Description == "" || meta.UnknownWhen == "" {
			t.Fatalf("fact %q missing WB06 metadata: %+v", name, meta)
		}
	}
}

func TestEmptyReachAndPropertyKeyIndependence(t *testing.T) {
	// An empty-reach CallExtent unknown cannot touch an unrelated value, even if
	// that value has an unknown dependency of its own.
	uEmpty := &graph.Unknown{Reason: "empty reach call", Extent: graph.CallExtent}
	unkDep := &graph.Value{Kind: "", Raw: "<jsx/>", Unknown: true}
	target := &graph.Value{Kind: "call", Name: "render", Deps: []*graph.Value{unkDep}}
	r, unc, bnd := uEmpty.ReachesDetail(target)
	if r || unc || bnd {
		t.Fatalf("empty-reach unknown must not report reach or uncertainty: reached=%v uncertain=%v bounded=%v", r, unc, bnd)
	}

	// Parsed JS/TS call with static object-literal property keys must not leak
	// Unknown onto an independent binding.
	src := `test('obj_keys', () => {
  setup({ configFile: false, logLevel: 'silent' });
  const output = readFile('out.js');
  expect(output).toContain('a');
});
`
	_, test := traceTest(t, "obj_keys.test.ts", src)
	var out *graph.Value
	for _, v := range test.Values {
		if v.Kind == "call" && v.Name == "readFile" {
			out = v
			break
		}
	}
	if out == nil {
		t.Fatalf("missing readFile value")
	}
	reached, uncertain := test.ReachedState(out)
	if reached || uncertain {
		t.Fatalf("static object-literal keys must not leak uncertainty to independent output: reached=%v uncertain=%v", reached, uncertain)
	}

	// Callback parameter shadowing vs captured outer write reach evidence.
	shadowSrc := `test('shadow_param', () => {
  let count = 0;
  register(count => count++);
  expect(count).toBe(0);
});
`
	_, shadowTest := traceTest(t, "shadow_param.test.ts", shadowSrc)
	if len(shadowTest.Checks) != 1 || len(shadowTest.Checks[0].Operands) == 0 {
		t.Fatalf("expected 1 check in shadow_param, got %d", len(shadowTest.Checks))
	}
	if r, unc := shadowTest.ReachedState(shadowTest.Checks[0].Operands[0]); r || unc {
		t.Fatalf("shadowed callback parameter must not reach outer count: reached=%v uncertain=%v", r, unc)
	}

	capSrc := `test('captured_outer', () => {
  let count = 0;
  register(() => count++);
  expect(count).toBe(0);
});
`
	_, capTest := traceTest(t, "captured_outer.test.ts", capSrc)
	if len(capTest.Checks) != 1 || len(capTest.Checks[0].Operands) == 0 {
		t.Fatalf("expected 1 check in captured_outer, got %d", len(capTest.Checks))
	}
	if r, _ := capTest.ReachedState(capTest.Checks[0].Operands[0]); !r {
		t.Fatalf("captured outer write must reach outer count")
	}
}

func TestPHPClosureCaptureSemantics(t *testing.T) {
	hasCapturedAssign := func(test *graph.Test) bool {
		for _, u := range test.Unknowns {
			if u.Reason == "captured assignment" {
				return true
			}
		}
		return false
	}

	cases := []struct {
		name               string
		src                string
		wantChecks         int
		wantCapturedAssign bool
		wantReachSubject   bool
	}{
		{
			name: "uncaptured_local_write",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $x = 0;
        $fn = function () { $x++; };
        $fn();
        $this->assertEquals(0, $x);
    }
}
`,
			wantChecks:         1,
			wantCapturedAssign: false,
			wantReachSubject:   false,
		},
		{
			name: "by_value_scalar_write",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $x = 0;
        $fn = function () use ($x) { $x++; };
        $fn();
        $this->assertEquals(0, $x);
    }
}
`,
			wantChecks:         1,
			wantCapturedAssign: false,
			wantReachSubject:   false,
		},
		{
			name: "by_ref_scalar_write",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $x = 0;
        $fn = function () use (&$x) { $x++; };
        $fn();
        $this->assertEquals(0, $x);
    }
}
`,
			wantChecks:         1,
			wantCapturedAssign: true,
			wantReachSubject:   true,
		},
		{
			name: "by_value_object_member_write",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $box = makeBox();
        $fn = function () use ($box) { $box->count++; };
        $this->assertEquals(0, $box->count);
        $fn();
        $this->assertEquals(0, $box->count);
    }
}
`,
			wantChecks:         2,
			wantCapturedAssign: true,
			wantReachSubject:   true,
		},
		{
			name: "by_value_object_member_read_only",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $box = makeBox();
        $fn = function () use ($box) { return $box->count; };
        $this->assertEquals(0, $box->count);
        $fn();
        $this->assertEquals(0, $box->count);
    }
}
`,
			wantChecks:         2,
			wantCapturedAssign: false,
			wantReachSubject:   false,
		},
		{
			name: "nested_by_value_then_by_ref_object_member_write",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $box = makeBox();
        $outer = function () use ($box) {
            $inner = function () use (&$box) { $box->count++; };
            $inner();
        };
        $this->assertEquals(0, $box->count);
        $outer();
        $this->assertEquals(0, $box->count);
    }
}
`,
			wantChecks:         2,
			wantCapturedAssign: true,
			wantReachSubject:   true,
		},
		{
			name: "by_ref_array_append",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $received = [];
        $fn = function ($item) use (&$received) { $received[] = $item; };
        $this->assertEquals([], $received);
        $fn(1);
        $this->assertEquals([1], $received);
    }
}
`,
			wantChecks:         2,
			wantCapturedAssign: true,
			wantReachSubject:   true,
		},
		{
			name: "by_value_array_append",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $received = [];
        $fn = function ($item) use ($received) { $received[] = $item; };
        $this->assertEquals([], $received);
        $fn(1);
        $this->assertEquals([], $received);
    }
}
`,
			wantChecks:         2,
			wantCapturedAssign: false,
			wantReachSubject:   false,
		},
		{
			name: "by_value_object_member_array_append",
			src: `<?php
use PHPUnit\Framework\TestCase;
final class T extends TestCase {
    public function testCase(): void {
        $box = makeBox();
        $fn = function ($item) use ($box) { $box->items[] = $item; };
        $this->assertEquals([], $box->items);
        $fn(1);
        $this->assertEquals([1], $box->items);
    }
}
`,
			wantChecks:         2,
			wantCapturedAssign: true,
			wantReachSubject:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, test := traceTest(t, tc.name+"Test.php", tc.src)
			if len(test.Checks) != tc.wantChecks {
				t.Fatalf("expected %d checks, got %d", tc.wantChecks, len(test.Checks))
			}
			for i, c := range test.Checks {
				if len(c.Operands) < 2 {
					t.Fatalf("check[%d] expected at least 2 operands, got %d", i, len(c.Operands))
				}
			}
			gotCap := hasCapturedAssign(test)
			if gotCap != tc.wantCapturedAssign {
				t.Fatalf("hasCapturedAssign = %v, want %v (unknowns=%+v)", gotCap, tc.wantCapturedAssign, test.Unknowns)
			}
			subj := test.Checks[len(test.Checks)-1].Operands[0]
			var reachedByCap bool
			for _, u := range test.Unknowns {
				if u.Reason == "captured assignment" {
					if r, _ := u.Reaches(subj); r {
						reachedByCap = true
					}
				}
			}
			if reachedByCap != tc.wantReachSubject {
				t.Fatalf("captured assignment reaches subject = %v, want %v (subj=%+v unknowns=%+v)", reachedByCap, tc.wantReachSubject, subj, test.Unknowns)
			}
		})
	}
}

func TestFlowsToDirectValueEdges(t *testing.T) {
	t.Run("direct receiver, argument, dependency, and origin consumer paths with unrelated control", func(t *testing.T) {
		recv := &graph.Value{Kind: "id", Raw: "svc"}
		arg := &graph.Value{Kind: "number", Raw: "7"}
		dep := &graph.Value{Kind: "id", Raw: "cfg"}
		unrelated := &graph.Value{Kind: "number", Raw: "99"}
		callOp := &graph.Operation{Name: "svc.run"}
		callVal := &graph.Value{
			Kind:     "call",
			Name:     "svc.run",
			Receiver: recv,
			Args:     []*graph.Value{arg},
			Deps:     []*graph.Value{dep},
			Origin:   callOp,
		}
		consumer := &graph.Value{Kind: "expression", Name: "+", Args: []*graph.Value{callVal}}
		a := newArena()
		for _, pair := range [][2]*graph.Value{
			{recv, callVal},
			{arg, callVal},
			{dep, callVal},
			{callVal, consumer},
			{recv, consumer},
			{arg, consumer},
			{dep, consumer},
		} {
			if got := a.fact("flows_to", []any{a.wrap(pair[0]), a.wrap(pair[1])}); got != query.True {
				t.Fatalf("flows_to(%s, %s) = %s, want True", pair[0].Raw, pair[1].Raw, got)
			}
		}
		if got := a.fact("flows_to", []any{a.wrap(unrelated), a.wrap(consumer)}); got != query.False {
			t.Fatalf("flows_to(unrelated, consumer) = %s, want False", got)
		}
	})

	t.Run("cycles and duplicate edges terminate cleanly", func(t *testing.T) {
		n1 := &graph.Value{Kind: "id", Raw: "n1"}
		n2 := &graph.Value{Kind: "id", Raw: "n2"}
		other := &graph.Value{Kind: "id", Raw: "other"}
		n1.Deps = []*graph.Value{n2, n2, n1}
		n1.Args = []*graph.Value{n2}
		n2.Deps = []*graph.Value{n1, n1}
		a := newArena()
		if got := a.fact("flows_to", []any{a.wrap(n1), a.wrap(n2)}); got != query.True {
			t.Fatalf("flows_to(n1, n2) in cycle = %s, want True", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(n2), a.wrap(n1)}); got != query.True {
			t.Fatalf("flows_to(n2, n1) in cycle = %s, want True", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(other), a.wrap(n1)}); got != query.False {
			t.Fatalf("flows_to(other, n1) = %s, want False", got)
		}
	})

	t.Run("certainFlow distinguishes unresolved input, summarized return, and awaited call", func(t *testing.T) {
		in := &graph.Value{Kind: "id", Raw: "in"}
		unrelated := &graph.Value{Kind: "id", Raw: "unrelated"}

		// Unresolved call receiving input without a summarized return: flows_to is Unknown, input_to is True.
		unresOp := &graph.Operation{Name: "opaque", Unknown: true}
		unresRes := &graph.Value{Kind: "call", Name: "opaque", Args: []*graph.Value{in}, Deps: []*graph.Value{in}, Origin: unresOp}

		// Summarized return explicitly naming input in Deps beyond its input occurrence: flows_to is True.
		sumOp := &graph.Operation{Name: "transform", Unknown: true, Summary: &graph.Summary{}}
		sumRes := &graph.Value{Kind: "call", Name: "transform", Args: []*graph.Value{in}, Deps: []*graph.Value{in, in}, Origin: sumOp}

		// Awaited call: certainFlow is True when Args[0].Awaited is true, Unknown when not awaited.
		awaitedIn := &graph.Value{Kind: "call", Name: "fetch", Awaited: true}
		awaitedRes := &graph.Value{Kind: "call", Name: "await", Args: []*graph.Value{awaitedIn}, Origin: &graph.Operation{Name: "await", Unknown: true}}
		notAwaitedIn := &graph.Value{Kind: "call", Name: "fetch", Awaited: false}
		notAwaitedRes := &graph.Value{Kind: "call", Name: "await", Args: []*graph.Value{notAwaitedIn}, Origin: &graph.Operation{Name: "await", Unknown: true}}

		a := newArena()
		if got := a.fact("flows_to", []any{a.wrap(in), a.wrap(unresRes)}); got != query.Unknown {
			t.Fatalf("unresolved call without summary return: flows_to = %s, want Unknown", got)
		}
		if got := a.fact("input_to", []any{a.wrap(in), a.wrap(unresRes)}); got != query.True {
			t.Fatalf("unresolved call without summary return: input_to = %s, want True", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(in), a.wrap(sumRes)}); got != query.True {
			t.Fatalf("summarized return naming input: flows_to = %s, want True", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(unrelated), a.wrap(sumRes)}); got != query.False {
			t.Fatalf("summarized return unrelated control: flows_to = %s, want False", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(awaitedIn), a.wrap(awaitedRes)}); got != query.True {
			t.Fatalf("awaited call: flows_to = %s, want True", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(notAwaitedIn), a.wrap(notAwaitedRes)}); got != query.Unknown {
			t.Fatalf("non-awaited await control: flows_to = %s, want Unknown", got)
		}
	})

	t.Run("4096 bound allows exact 4096 unique values with duplicate edges and withholds at 4097th", func(t *testing.T) {
		unrelated := &graph.Value{Kind: "id", Raw: "unrelated"}
		// Exact 4096 unique nodes (head + 4095 steps) with duplicate Args and Deps on every node.
		head4096 := &graph.Value{Kind: "id", Raw: "n0"}
		cur4096 := head4096
		for range 4095 {
			cur4096 = &graph.Value{Kind: "expression", Name: "+", Args: []*graph.Value{cur4096, cur4096}, Deps: []*graph.Value{cur4096, cur4096}}
		}
		// 4097 unique nodes (head + 4096 steps): 4097th distinct node must trip Unknown.
		head4097 := &graph.Value{Kind: "id", Raw: "m0"}
		cur4097 := head4097
		for range 4096 {
			cur4097 = &graph.Value{Kind: "expression", Name: "+", Deps: []*graph.Value{cur4097}}
		}
		a := newArena()
		if got := a.fact("flows_to", []any{a.wrap(head4096), a.wrap(cur4096)}); got != query.True {
			t.Fatalf("exact 4096 unique nodes with duplicates: flows_to(head, cur) = %s, want True", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(unrelated), a.wrap(cur4096)}); got != query.False {
			t.Fatalf("exact 4096 unique nodes with duplicates: flows_to(unrelated, cur) = %s, want False", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(head4097), a.wrap(cur4097)}); got != query.Unknown {
			t.Fatalf("4097 distinct nodes: flows_to(head, cur) = %s, want Unknown", got)
		}
		if got := a.fact("flows_to", []any{a.wrap(unrelated), a.wrap(cur4097)}); got != query.Unknown {
			t.Fatalf("4097 distinct nodes: flows_to(unrelated, cur) = %s, want Unknown", got)
		}
	})
}

func TestPathCheckMembership(t *testing.T) {
	const source = `schema: thinmint.rules/v1
rules:
- id: Checked
  scope: test
  title: Path reaches a check
  severity: low
  claim: cannot_fail
  witness: feasible_path
  risk: Probe.
  advice: None.
  select:
    from: test.paths
    as: route
    where:
      exists: {from: route.checks, as: c, where: {fact: [same, c, c]}}
`
	plan, err := query.Compile([]query.Source{{Name: "paths.yaml", Data: []byte(source)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, py, goBody     string
		paths, matches, open int
	}{
		{"may check", "verify(x)", "verify(x)", 1, 0, 1},
		{"only literal", "verify(1)", "verify(1)", 1, 0, 0},
		{"earlier check", "assert x == 3\n    verify(x)", "if x != 3 { t.Fatal() }; verify(x)", 1, 1, 0},
		{"separate return", "if flag:\n        verify(x)\n        return", "if testing.Short() { verify(x); return }", 2, 0, 1},
		{"shared check", "assert x == 3\n    if flag:\n        verify(x)", "if x != 3 { t.Fatal() }; if testing.Short() { verify(x) }", 1, 1, 1},
		// The surviving path's checks and the set of paths are both incomplete.
		{"merged history", "if flag:\n        verify(x)", "if testing.Short() { verify(x) }", 1, 0, 2},
	} {
		for path, src := range map[string]string{
			"test_sample.py": "from vendor import compute, flag, verify\ndef test_total():\n    x = compute()\n    " + tc.py + "\n",
			"sample_test.go": "package sample\nimport \"testing\"\nfunc TestTotal(t *testing.T) { x := compute(); _ = x; " + tc.goBody + " }",
		} {
			t.Run(tc.name+"/"+path, func(t *testing.T) {
				a, test := traceTest(t, path, src)
				got := plan.Eval("test", fields{"test": a.wrap(test)}, a.fact)
				if len(test.Paths) != tc.paths || len(got.Matches) != tc.matches || got.Unknown != tc.open {
					t.Errorf("paths=%d matches=%d unknown=%d gaps=%v", len(test.Paths), len(got.Matches), got.Unknown, got.Open)
				}
				for _, p := range test.Paths {
					if len(p.Checks) == 0 {
						if _, known := test.ChecksNothingOn(p); known == a.wrap(p).Incomplete["checks"] {
							t.Errorf("path emptiness and check membership disagree at %v", p.Steps)
						}
					}
					if a.wrap(p).Incomplete["exits"] {
						t.Error("possible call failure hid explicit exits")
					}
				}
			})
		}
	}
}
