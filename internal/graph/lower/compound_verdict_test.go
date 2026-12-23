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
		t.Errorf("both: sawBypassFail=%v, sawRightOnlyFail=%v, want both true", sawBypassFail, sawRightOnlyFail)
	}
}
