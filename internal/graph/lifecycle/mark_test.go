package lifecycle

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func TestMergeAssumedDeduplicatesAndPreservesOrder(t *testing.T) {
	t.Parallel()
	if got := mergeAssumed(nil, nil); got != nil {
		t.Fatalf("mergeAssumed(nil, nil) = %v, want nil", got)
	}
	a1 := resolve.Assumption{Reason: resolve.HolderLacks, Name: "first", Span: syntax.Span{Path: "a.rs", Start: 1, End: 5}}
	a2 := resolve.Assumption{Reason: resolve.HolderLacks, Name: "second", Span: syntax.Span{Path: "b.rs", Start: 10, End: 15}}
	a3 := resolve.Assumption{Reason: resolve.HolderLacks, Name: "third", Span: syntax.Span{Path: "c.rs", Start: 20, End: 25}}

	got := mergeAssumed([]resolve.Assumption{a1, a2, a1}, []resolve.Assumption{a2, a3, a1})
	want := []resolve.Assumption{a1, a2, a3}
	if !slices.Equal(got, want) {
		t.Fatalf("mergeAssumed = %+v, want %+v", got, want)
	}
}
