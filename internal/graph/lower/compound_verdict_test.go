package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Each recorded failure exit on a compound verdict branch must refer only to a
// check that actually ran and did not hold on that path.
func TestCompoundVerdictFailureCheckIdentity(t *testing.T) {
	const rest = "import \"github.com/stretchr/testify/assert\""

	failedChecks := func(p *graph.Path) []*graph.Check {
		var out []*graph.Check
		for _, ex := range p.Exits {
			if ex.Kind == byFailure && ex.Check != nil {
				out = append(out, ex.Check)
			}
		}
		return out
	}
	hasOp := func(p *graph.Path, name string) bool {
		return slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == name })
	}

	// 1. Known failing first operand with side-effecting right operand:
	//    sideEffect() never runs on any path, only the first check exists and fails.
	firstFails := testOf(t, "go", "if !assert.True(t, 1 == 2 && sideEffect()) {\n\tnote()\n}", rest)
	if len(firstFails.Checks) != 1 {
		t.Fatalf("firstFails: got %d checks, want 1", len(firstFails.Checks))
	}
	c0 := firstFails.Checks[0]
	sawFirstFail := false
	for _, p := range firstFails.Paths {
		if hasOp(p, "sideEffect") {
			t.Error("firstFails: sideEffect() ran on a modeled path")
		}
		fcs := failedChecks(p)
		for _, fc := range fcs {
			if fc != c0 {
				t.Errorf("firstFails: failure exit refers to unexpected check %q", fc.Expr)
			}
			if !slices.Contains(p.Checks, fc) {
				t.Errorf("firstFails: failure exit refers to check %q not in p.Checks", fc.Expr)
			}
		}
		if hasOp(p, "note") && slices.Equal(fcs, []*graph.Check{c0}) {
			sawFirstFail = true
		}
	}
	if !sawFirstFail {
		for i, p := range firstFails.Paths {
			t.Logf("firstFails path[%d]: ops=%v checks=%d exits=%v", i, len(p.Operations), len(p.Checks), p.Exits)
		}
		t.Error("firstFails: expected failure exit for first check on failing branch")
	}

	// 2. Converse: known passing first comparison with failing second comparison:
	//    sideEffect() runs, both checks exist, and only the second check is recorded
	//    as failed on the !assert.True branch (never the known-true first check).
	secondFails := testOf(t, "go", "if !assert.True(t, 1 == 1 && sideEffect() == 2) {\n\tnote()\n}", rest)
	if len(secondFails.Checks) != 2 {
		t.Fatalf("secondFails: got %d checks, want 2", len(secondFails.Checks))
	}
	trueChk, rightChk := secondFails.Checks[0], secondFails.Checks[1]
	sawRightFail := false
	for _, p := range secondFails.Paths {
		if !hasOp(p, "sideEffect") {
			t.Error("secondFails: sideEffect() missing from modeled path")
		}
		fcs := failedChecks(p)
		for _, fc := range fcs {
			if fc == trueChk {
				t.Error("secondFails: known-true first check was falsely recorded as failed")
			}
			if !slices.Contains(p.Checks, fc) {
				t.Errorf("secondFails: failure exit refers to check %q not in p.Checks", fc.Expr)
			}
		}
		if hasOp(p, "note") && slices.Equal(fcs, []*graph.Check{rightChk}) {
			sawRightFail = true
		}
	}
	if !sawRightFail {
		t.Error("secondFails: expected failure exit for second check only on failing branch")
	}

	// 3. Unknown first operand with side-effecting right operand:
	//    on the bypass path (left false), sideEffect() op and check are absent and
	//    only left() is recorded as failed; on the continuing failing path (left true),
	//    sideEffect() op and check are present and only sideEffect() is recorded as failed.
	both := testOf(t, "go", "if !assert.True(t, left() && sideEffect()) {\n\tnote()\n}", rest)
	if len(both.Checks) != 2 {
		t.Fatalf("both: got %d checks, want 2", len(both.Checks))
	}
	leftChk, sideChk := both.Checks[0], both.Checks[1]
	sawBypassFail, sawRightOnlyFail := false, false
	for _, p := range both.Paths {
		fcs := failedChecks(p)
		for _, fc := range fcs {
			if !slices.Contains(p.Checks, fc) {
				t.Errorf("both: failure exit refers to check %q that did not run on path", fc.Expr)
			}
		}
		if !hasOp(p, "note") {
			continue
		}
		hasSideOp, hasSideChk := hasOp(p, "sideEffect"), slices.Contains(p.Checks, sideChk)
		if hasSideOp != hasSideChk {
			t.Errorf("both: sideEffect op=%v != check=%v on failing path", hasSideOp, hasSideChk)
		}
		if !hasSideOp && slices.Equal(fcs, []*graph.Check{leftChk}) {
			sawBypassFail = true
		}
		if hasSideOp && slices.Equal(fcs, []*graph.Check{sideChk}) {
			sawRightOnlyFail = true
		}
	}
	if !sawBypassFail || !sawRightOnlyFail {
		for i, p := range both.Paths {
			t.Logf("both path[%d]: note=%v sideOp=%v sideChk=%v fcs=%d exits=%v", i, hasOp(p, "note"), hasOp(p, "sideEffect"), slices.Contains(p.Checks, sideChk), len(failedChecks(p)), p.Exits)
		}
		t.Errorf("both: sawBypassFail=%v, sawRightOnlyFail=%v, want both true", sawBypassFail, sawRightOnlyFail)
	}
}

func TestCheckStatusSharedPrefixAndOneSided(t *testing.T) {
	c := &graph.Check{Expr: "a"}
	ex := &graph.Exit{Kind: byFailure, Check: c}

	// Shared-prefix failure before a fork merged with either.
	prefix := (&event{depth: 1, what: "before"}).then(c).then(ex)
	left := prefix.then("left")
	right := prefix.then("right")
	merged := left.or(right)
	work := 0
	st := merged.checkStatus(c, 1, map[*event]checkState{}, &work)
	if st.ran != yes || st.failed != yes {
		t.Errorf("shared-prefix either: got %+v, want {yes yes}", st)
	}

	// Genuinely one-sided exit after a shared check.
	base := (&event{depth: 1, what: "before"}).then(c)
	failedSide := base.then(ex).then("left")
	cleanSide := base.then("right")
	oneSided := failedSide.or(cleanSide)
	work = 0
	st = oneSided.checkStatus(c, 1, map[*event]checkState{}, &work)
	if st.ran != yes || st.failed != perhaps {
		t.Errorf("one-sided either: got %+v, want {yes perhaps}", st)
	}

	// Depth cutoff stops before older history and stays O(1) relative to prefix length.
	deep := &event{depth: 1, what: "start"}
	for i := 0; i < 200; i++ {
		deep = deep.then("earlier")
	}
	cutoff := deep.depth
	after := deep.then("bypass")
	work = 0
	st = after.checkStatus(c, cutoff, map[*event]checkState{}, &work)
	if st.ran != no || st.failed != no {
		t.Errorf("cutoff: got %+v, want {no no}", st)
	}
	if work > 3 {
		t.Errorf("cutoff: visited %d events, want <= 3", work)
	}
}

func TestCompoundVerdictSharedExitAndAmbiguousJoin(t *testing.T) {
	const rest = "import \"github.com/stretchr/testify/assert\""

	// Shared exit object identity: two paths entering !assert.True(...) both record
	// the failure of the second conjunct; if they share one *graph.Exit instance,
	// a subsequent history merge preserves that failure exit.
	shared := testOf(t, "go", `if cond() {
	assert.True(t, a())
} else {
	assert.True(t, b())
}
if !assert.True(t, 1 == 1 && sideEffect() == 2) {
	note()
}`, rest)
	if len(shared.Checks) != 4 {
		t.Fatalf("shared: got %d checks, want 4", len(shared.Checks))
	}
	secondChk := shared.Checks[3]
	var noteExits []*graph.Exit
	for _, p := range shared.Paths {
		if !slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == "note" }) {
			continue
		}
		for _, ex := range p.Exits {
			if ex.Kind == byFailure && ex.Check == secondChk {
				noteExits = append(noteExits, ex)
			}
		}
	}
	if len(noteExits) < 2 {
		t.Fatalf("shared: expected >= 2 failing paths with note(), got %d", len(noteExits))
	}
	for i := 1; i < len(noteExits); i++ {
		if noteExits[i] != noteExits[0] {
			t.Errorf("shared: failing paths allocated distinct *graph.Exit instances (%p != %p)", noteExits[i], noteExits[0])
		}
	}

	// Ambiguous/joined path: when neither conjunct's truth is known on a path,
	// failedOn must not attach multiple definite failures to one short-circuit expression.
	m := &maker{test: &graph.Test{}, about: map[*graph.Value]about{}}
	mem := newMemory()
	w := state{
		maker:     m,
		memory:    mem,
		knowledge: knowledge{maker: m},
		scope:     scope{ways: ways{maker: m, memory: mem, region: &graph.Region{}}},
	}
	c1 := &graph.Check{Expr: "a()"}
	c2 := &graph.Check{Expr: "b()"}
	v1 := &graph.Value{Kind: "call", Name: "a"}
	v2 := &graph.Value{Kind: "call", Name: "b"}
	p := path{last: (&event{depth: 1, what: c1}).then(c2)}
	f := flow{paths: []path{p}}
	w.failedOn(&f, []verdictCheck{
		{check: c1, condition: v1, since: 0},
		{check: c2, condition: v2, since: 0},
	})
	h := histories{both: map[*event]told{}}
	ev := h.of(f.paths[0].last, nil).events
	failCount := 0
	for _, x := range ev {
		if ex, ok := x.(*graph.Exit); ok && ex.Kind == byFailure {
			failCount++
		}
	}
	if failCount != 0 {
		t.Errorf("ambiguous join: got %d definite failures, want 0", failCount)
	}
}
