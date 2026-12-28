package engine

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestCalleeOwnerTransfers(t *testing.T) {
	const owner, helper = "a#test.py", "b#test.py"
	moves := fileMoves{owner: {from: helper, to: helper}, helper: {from: owner, to: owner}}
	call := func(path string) *graph.Operation {
		return &graph.Operation{Name: "record", StableTarget: path + "#Shop#record/1", Summary: &graph.Summary{Span: graph.Span{Path: path}}}
	}
	var current fileMoves
	local, external := current.operationKey(call(helper), helper), current.operationKey(call(owner), helper)
	if local == external || moves.operationKey(call(owner), owner) != local || moves.operationKey(call(helper), owner) != external {
		t.Fatal("owner and helper must retain distinct roles across an exchange")
	}
	for _, summary := range []*graph.Summary{nil, {}, {Span: graph.Span{Path: owner}}} {
		op := call(helper)
		op.Summary = summary
		if moves.operationKey(op, owner) != current.operationKey(op, owner) {
			t.Fatalf("unproved transfer using summary %+v", summary)
		}
	}
}

// One uncertain prior call can affect one claim without making each of the
// other claims pay for another traversal of the base.
func TestUnmatchedClaimWork(t *testing.T) {
	calls := func(first, count int, known bool) []*graph.Test {
		at := graph.Span{Path: "test_x.py", Line: 1, End: 20 * (count + 1)}
		test := &graph.Test{Name: "test_jobs", Lang: "py", Span: at, DeclarationHash: [32]byte{byte(count)}, Paths: []*graph.Path{{}}}
		for i := range count {
			span := graph.Span{Path: at.Path, Line: i + 2, Start: (i + 1) * 20, End: (i+1)*20 + 10}
			test.Operations = append(test.Operations, &graph.Operation{Span: span, Name: fmt.Sprintf("call%d", first+i), Production: known, Unknown: !known})
		}
		return []*graph.Test{test}
	}
	const last = 127
	prior := calls(0, last+1, false)
	policy := fmt.Sprintf(callsTemplate, "fact: [production, op]")
	allocations := func(n int) float64 {
		current := calls(last, n, true)
		return testing.AllocsPerRun(3, func() {
			r := analyzedWith(t, Registry(), policy, current, prior)
			if len(r.Run.Errors) != 0 || len(r.Groups) != 1 || len(r.Groups[0].Findings) != n || len(r.GateFindings(true)) != n-1 {
				t.Fatalf("%d calls: errors %v, groups %v", n, r.Run.Errors, r.Groups)
			}
			for _, f := range r.Groups[0].Findings {
				if f.BaseUnknown != (f.Span.Line == current[0].Operations[0].Line) {
					t.Fatalf("line %d: base unknown %v", f.Span.Line, f.BaseUnknown)
				}
			}
		})
	}
	one, many := allocations(1), allocations(32)
	t.Logf("one claim %.0f allocations, 32 claims %.0f", one, many)
	if many > 4*one {
		t.Fatalf("comparison allocations grew from %.0f to %.0f", one, many)
	}
}
