package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestUnifiedCheckEvaluation(t *testing.T) {
	// Tolerance check (WE01): allclose(x, 120, 1) accepts 120.5 and rejects 125.
	tol := &graph.Check{
		Kind: "allclose",
		Operands: []*graph.Value{
			{Kind: "call", Name: "f"},
			{Kind: "number", Raw: "120"},
			{Kind: "number", Raw: "1"},
		},
	}
	if got := EvaluateCheck(tol, CandidateValue{Kind: "number", Number: 120.5}); got != query.True {
		t.Fatalf("expected allclose to accept 120.5, got %s", got)
	}
	if got := EvaluateCheck(tol, CandidateValue{Kind: "number", Number: 125}); got != query.False {
		t.Fatalf("expected allclose to reject 125, got %s", got)
	}

	// Unmodeled check stays Unknown (never guesses).
	unmodeled := &graph.Check{Kind: "condition"}
	if got := EvaluateCheck(unmodeled, CandidateValue{Kind: "number", Number: 0}); got != query.Unknown {
		t.Fatalf("expected unmodeled check to return Unknown, got %s", got)
	}
}

func TestAdmitsReplayAndRejection(t *testing.T) {
	subj := &graph.Value{Kind: "call", Name: "f", Raw: "f(1)"}
	presentCheck := &graph.Check{Kind: "present", Operands: []*graph.Value{subj}}
	equalCheck := &graph.Check{Kind: "equal", Operands: []*graph.Value{subj, {Kind: "text", Raw: `"ok"`}}}

	test := &graph.Test{
		Name:   "test_admits",
		Checks: []*graph.Check{presentCheck},
	}
	// Present check alone admits empty string "" and different_constant.
	obs := &observation{test: test, result: subj, checks: []*graph.Check{presentCheck}}
	if truth, label := admitsCandidate(obs, "empty"); truth != query.True || label != `""` {
		t.Fatalf("expected admits(empty) == True with \"\", got (%s, %q)", truth, label)
	}

	// Adding an exact equality check rejects different_constant.
	obsStrict := &observation{test: test, result: subj, checks: []*graph.Check{presentCheck, equalCheck}}
	if truth, _ := admitsCandidate(obsStrict, "empty"); truth != query.False {
		t.Fatalf("expected strict observation to reject empty, got %s", truth)
	}

	// An unmodeled check keeps admits Unknown.
	obsUnknown := &observation{test: test, result: subj, checks: []*graph.Check{presentCheck, {Kind: "condition", Operands: []*graph.Value{subj}}}}
	if truth, _ := admitsCandidate(obsUnknown, "empty"); truth != query.Unknown {
		t.Fatalf("expected observation with unmodeled check to yield Unknown, got %s", truth)
	}
}
