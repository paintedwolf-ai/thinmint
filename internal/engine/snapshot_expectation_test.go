package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestTrackedSnapshotExpectationTruthTable(t *testing.T) {
	tracked := map[string]bool{"__snapshots__/ui.test.ts.snap": true}
	emptyTracked := map[string]bool{}
	snap := &graph.Check{Kind: "equal", Variant: "snapshot", Span: graph.Span{Path: "ui.test.ts", Line: 2}}
	plain := &graph.Check{Kind: "equal", Span: graph.Span{Path: "ui.test.ts", Line: 2}}

	// Ordinary non-snapshot check must NOT be falsely proved tracked.
	if got := trackedSnapshotExpectation(tracked, plain); got != query.False {
		t.Fatalf("non-snapshot check got %v, want False", got)
	}
	if got := trackedSnapshotExpectation(nil, plain); got != query.False {
		t.Fatalf("non-snapshot check with nil tracked context got %v, want False", got)
	}

	// Tracked snapshot file -> True.
	if got := trackedSnapshotExpectation(tracked, snap); got != query.True {
		t.Fatalf("tracked snapshot got %v, want True", got)
	}

	// Absent snapshot file -> False.
	if got := trackedSnapshotExpectation(emptyTracked, snap); got != query.False {
		t.Fatalf("absent snapshot got %v, want False", got)
	}

	// Unknown tracking context -> Unknown under both positive and negated polarities.
	if got := trackedSnapshotExpectation(nil, snap); got != query.Unknown {
		t.Fatalf("nil tracking context got %v, want Unknown", got)
	}
	src := query.Source{
		Name: "snap_polarity.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: POS
    title: Positive tracked
    scope: test
    severity: low
    claim: admits
    select:
      from: test.checks
      as: item
      where:
        fact: [tracked_expectation, item]
    witness: paired_slice
    risk: Risk.
    advice: Advice.
  - id: NEG
    title: Negated tracked
    scope: test
    severity: low
    claim: admits
    select:
      from: test.checks
      as: item
      where:
        all:
          - fact: [check_variant, item, snapshot]
          - not:
              fact: [tracked_expectation, item]
    witness: paired_slice
    risk: Risk.
    advice: Advice.
`),
	}
	plan, err := query.Compile([]query.Source{src}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	testObj := &graph.Test{Name: "snap", Span: graph.Span{Path: "ui.test.ts", Line: 1}, Checks: []*graph.Check{snap}}
	a := newArena()
	res := plan.Eval("test", fields{"test": a.wrap(testObj)}, a.fact)
	if len(res.Matches) != 0 {
		t.Fatalf("nil tracking context must abstain under both polarities, got matches %+v", res.Matches)
	}
	if res.Unknown < 2 {
		t.Fatalf("nil tracking context must record unknown under both polarities, got Unknown=%d", res.Unknown)
	}
}
