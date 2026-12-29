package lifecycle

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestMergeAssumedDeduplicatesAndPreservesOrder(t *testing.T) {
	t.Parallel()
	if got := mergeAssumed(nil, nil); got != nil {
		t.Fatalf("mergeAssumed(nil, nil) = %v, want nil", got)
	}
	a1 := resolve.Assumption{Reason: resolve.HolderLacks, Name: "first"}
	a2 := resolve.Assumption{Reason: resolve.ImportSupplies, Name: "second"}
	a3 := resolve.Assumption{Reason: resolve.AnnotationKeeps, Name: "third"}

	got := mergeAssumed([]resolve.Assumption{a1, a2, a1}, []resolve.Assumption{a2, a3, a1})
	want := []resolve.Assumption{a1, a2, a3}
	if !slices.Equal(got, want) {
		t.Fatalf("mergeAssumed = %+v, want %+v", got, want)
	}
}
