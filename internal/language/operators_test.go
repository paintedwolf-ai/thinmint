package language_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// The operators a type can define are those of the tree. The two packages
// cannot share the list, since syntax reads the rules.
func TestOperatorsOfTheTree(t *testing.T) {
	field, _ := reflect.TypeFor[language.ValueRules]().FieldByName("OperatorUser")
	want := []string{"truth", "text", "iterate", "index"}
	for _, op := range syntax.Operators {
		want = append(want, string(op))
	}
	got := strings.Fields(field.Tag.Get("oneof"))
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
