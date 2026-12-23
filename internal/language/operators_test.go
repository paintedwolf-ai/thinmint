package language_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// The operators a type can define are those of the tree. The two packages
// cannot share the list, since syntax reads the rules.
func TestOperatorsOfTheTree(t *testing.T) {
	want := []string{"truth", "text", "size", "iterate", "index"}
	for _, op := range syntax.Operators {
		want = append(want, string(op))
	}
	got := slices.Clone(language.Overloadable)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
