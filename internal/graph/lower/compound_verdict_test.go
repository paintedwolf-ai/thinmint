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

func TestCompoundVerdictSharedExitAndAmbiguousJoin(t *testing.T) {
	const rest = "import \"github.com/stretchr/testify/assert\""

	// Shared exit object identity: two paths entering !assert.True(...) both record
	// the failure of the second conjunct; sharing one *graph.Exit instance keeps
	// later history joins intact.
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
	// failedOn must still record one known failure exit (so the failing branch is
	// never modeled as passing) without fabricating a conjunct identity.
	m := &maker{test: &graph.Test{}, about: map[*graph.Value]about{}}
	mem := newMemory()
	w := state{
		maker:     m,
		memory:    mem,
		knowledge: knowledge{maker: m},
		scope:     scope{ways: ways{maker: m, memory: mem, region: &graph.Region{}}},
	}
	prior := &graph.Check{Expr: "prior()"}
	priorExit := &graph.Exit{Kind: byFailure, Check: prior}
	c1 := &graph.Check{Expr: "a()"}
	c2 := &graph.Check{Expr: "b()"}
	v1 := &graph.Value{Kind: "call", Name: "a"}
	v2 := &graph.Value{Kind: "call", Name: "b"}
	p := path{last: (&event{depth: 1, what: prior}).then(priorExit).then(c1).then(c2)}
	f := flow{paths: []path{p}}
	of := &verdictOf{
		at: graph.Span{Line: 10},
		checks: []verdictCheck{
			{check: c1, condition: v1},
			{check: c2, condition: v2},
		},
	}
	// Calling failedOn twice with the same verdict must record one anonymous
	// fallback exit (no duplicate) while preserving prior failure evidence, and
	// turn the non-unknown failing path unsuccessful while a passing sibling stays successful.
	w.failedOn(&f, of)
	w.failedOn(&f, of)
	h := histories{both: map[*event]told{}}
	failedPath := h.facts(f.paths[0])
	if failedPath.Unknown {
		t.Fatal("ambiguous join: expected non-unknown path so failure exit itself decides IsSuccessful")
	}
	if failedPath.IsSuccessful() {
		t.Error("ambiguous join: path with anonymous fallback failure was modeled as successful")
	}
	passPath := h.facts(path{last: (&event{depth: 1, what: c1}).then(c2)})
	if !passPath.IsSuccessful() {
		t.Error("ambiguous join: passing control path was not modeled as successful")
	}
	var fails []*graph.Exit
	for _, ex := range failedPath.Exits {
		if ex.Kind == byFailure {
			fails = append(fails, ex)
		}
	}
	if len(fails) != 2 {
		t.Fatalf("ambiguous join repeated verdict: got %d failure exits, want 2 (1 prior + 1 anonymous fallback)", len(fails))
	}
	if fails[0] != priorExit {
		t.Errorf("ambiguous join repeated verdict: prior failure evidence lost (%v)", fails[0])
	}
	if fails[1].Check != nil {
		t.Errorf("ambiguous join repeated verdict: fabricated Check=%q on collapsed path, want nil", fails[1].Check.Expr)
	}

	// Repeated use of the same attributed verdict must not duplicate failures
	// and must preserve prior evidence on the path.
	repeated := testOf(t, "go", `assert.True(t, 1 == 2)
ok := assert.True(t, left() && sideEffect())
if !ok {
	first()
}
if !ok {
	return
}`, rest)
	if len(repeated.Checks) != 3 {
		t.Fatalf("repeated: got %d checks, want 3", len(repeated.Checks))
	}
	priorChk, leftChk, sideChk := repeated.Checks[0], repeated.Checks[1], repeated.Checks[2]
	sawLeftOnce, sawSideOnce := false, false
	for _, rp := range repeated.Paths {
		if !rp.HasExit(byReturn) {
			continue
		}
		counts := map[*graph.Check]int{}
		for _, ex := range rp.Exits {
			if ex.Kind == byFailure {
				counts[ex.Check]++
			}
		}
		if counts[priorChk] != 1 {
			t.Errorf("repeated: prior check failure count=%d, want 1", counts[priorChk])
		}
		if counts[leftChk] > 1 || counts[sideChk] > 1 {
			t.Errorf("repeated: duplicate failure exit recorded (left=%d, side=%d)", counts[leftChk], counts[sideChk])
		}
		if counts[leftChk] == 1 && counts[sideChk] == 0 {
			sawLeftOnce = true
		}
		if counts[leftChk] == 0 && counts[sideChk] == 1 {
			sawSideOnce = true
		}
	}
	if !sawLeftOnce || !sawSideOnce {
		t.Errorf("repeated: sawLeftOnce=%v, sawSideOnce=%v, want both true", sawLeftOnce, sawSideOnce)
	}
}

func TestCompoundVerdictOverMaxPaths(t *testing.T) {
	const rest = "import \"github.com/stretchr/testify/assert\""

	build := func(branches int) string {
		var body string
		for i := 0; i < branches; i++ {
			body += "if cond() {\n\tassert.True(t, step())\n}\n"
		}
		body += "if !assert.True(t, a() && b()) {\n\treturn\n}\nassert.True(t, after())"
		return body
	}

	// Over maxPaths: prior independent branches exceed maxPaths before the
	// compound verdict split. Assert the path limit is recorded and that any
	// retained returning path carries a byFailure exit (while collapsed paths
	// are explicitly marked Unknown rather than falsely claiming success).
	over := testOf(t, "go", build(9), rest)
	if !slices.Contains(over.Cost.Limits, "path limit") {
		t.Fatalf("over maxPaths: expected path limit to be hit, got limits=%v", over.Cost.Limits)
	}
	if len(over.Paths) == 0 {
		t.Fatal("over maxPaths: expected at least one modeled path")
	}
	if !slices.ContainsFunc(over.Exits, func(ex *graph.Exit) bool { return ex.Kind == byReturn }) {
		t.Fatal("over maxPaths: expected return exit in test exits")
	}
	sawUnknown := false
	for _, p := range over.Paths {
		if p.Unknown {
			sawUnknown = true
			continue
		}
		if p.HasExit(byReturn) {
			if p.IsSuccessful() {
				t.Errorf("over maxPaths: non-unknown returning path after !assert.True(a() && b()) was modeled as successful")
			}
			if !slices.ContainsFunc(p.Exits, func(ex *graph.Exit) bool { return ex.Kind == byFailure }) {
				t.Errorf("over maxPaths: non-unknown returning path missing byFailure exit")
			}
		}
	}
	if !sawUnknown {
		t.Error("over maxPaths: expected collapsed path to record Unknown uncertainty")
	}

	// Below maxPaths control: preserves exact per-conjunct identities on
	// returning failure paths AND retains a genuine successful control path.
	under := testOf(t, "go", build(1), rest)
	n := len(under.Checks)
	if n < 3 {
		t.Fatalf("under maxPaths: got %d checks, want >= 3", n)
	}
	aChk, bChk := under.Checks[n-3], under.Checks[n-2]
	sawA, sawB, sawPass := false, false, false
	for _, p := range under.Paths {
		if !p.HasExit(byReturn) {
			if p.IsSuccessful() {
				sawPass = true
			}
			continue
		}
		if p.Unknown || p.IsSuccessful() {
			t.Errorf("under maxPaths: returning path unknown=%v successful=%v, want false/false", p.Unknown, p.IsSuccessful())
		}
		for _, ex := range p.Exits {
			if ex.Kind != byFailure {
				continue
			}
			if ex.Check == aChk {
				sawA = true
			}
			if ex.Check == bChk {
				sawB = true
			}
		}
	}
	if !sawA || !sawB || !sawPass {
		t.Errorf("under maxPaths: sawA=%v, sawB=%v, sawPass=%v, want all true", sawA, sawB, sawPass)
	}
}
