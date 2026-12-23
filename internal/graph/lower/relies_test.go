package lower

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestRelianceDedupOrderCloneTruncateAndScaling(t *testing.T) {
	const n = 1500
	items := make([]resolve.Assumption, n)
	for i := range items {
		items[i] = resolve.Assumption{Reason: resolve.SetsElsewhere, Name: fmt.Sprintf("a%d", i)}
	}

	var r reliance
	allocs := testing.AllocsPerRun(1, func() {
		r = reliance{}
		for i := range n {
			r.add(items[i], items[i])
		}
		// Re-adding all existing items must allocate nothing.
		r.add(items...)
	})
	if !slices.Equal(r.on, items) {
		t.Fatalf("reliance order/dedup mismatch: got len %d, want %d", len(r.on), n)
	}
	if allocs > 300 {
		t.Fatalf("reliance.add allocated too much: %.0f allocs for %d items", allocs, n)
	}

	// Subtest cloneFrom + truncate must keep seen in sync so a truncated item can be re-added.
	var child reliance
	child.cloneFrom(&r)
	before := len(child.on)
	extra := resolve.Assumption{Reason: resolve.CodeRan, Name: "subtest_only"}
	child.add(extra)
	if len(child.on) != before+1 || len(r.on) != before {
		t.Fatalf("cloneFrom did not isolate parent/child")
	}
	child.truncate(before)
	if len(child.on) != before {
		t.Fatalf("truncate failed: got %d, want %d", len(child.on), before)
	}
	child.add(extra)
	if len(child.on) != before+1 || child.on[before] != extra {
		t.Fatalf("re-adding truncated assumption failed: seen map was stale")
	}
}
