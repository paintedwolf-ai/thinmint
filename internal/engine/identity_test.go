package engine

import (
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
