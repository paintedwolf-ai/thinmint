package engine

import (
	"os"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestInspectFactsLoopParameterRoles(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	testgit.IsolateProcess(t)
	const file = "pair_test.go"
	const src = `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestPair(t *testing.T) {
	for k, v := range map[int]int{2: 10} {
		t.Run("child", func(t *testing.T) {
			assert.Equal(t, 1, k)
			assert.Equal(t, 1, v)
		})
	}
}
`
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", file},
		{"commit", "-qm", "base"},
	} {
		testgit.Run(t, dir, args...)
	}
	rep, err := InspectFacts(Options{
		Frameworks: frameworks.Builtin(),
		Workers:    1,
		Paths:      []string{file},
	}, file+"::TestPair/child[0]", "Value", "")
	if err != nil {
		t.Fatalf("InspectFacts: %v", err)
	}
	type labelRole struct{ label, role string }
	counts := map[labelRole]int{}
	for _, e := range rep.Entities {
		if e.Kind == "Value" {
			counts[labelRole{e.Label, e.Role}]++
		}
	}
	if counts[labelRole{"2", "parameter"}] != 1 {
		t.Errorf("key parameter \"2\" count = %d, want 1 (all=%v)", counts[labelRole{"2", "parameter"}], counts)
	}
	if counts[labelRole{"10", "parameter"}] != 1 {
		t.Errorf("item parameter \"10\" count = %d, want 1 (all=%v)", counts[labelRole{"10", "parameter"}], counts)
	}
	if counts[labelRole{"1", "parameter"}] != 0 {
		t.Errorf("non-parameter expected literal \"1\" classified as parameter %d times (all=%v)", counts[labelRole{"1", "parameter"}], counts)
	}
	if counts[labelRole{"1", "expected"}] != 2 {
		t.Errorf("expected literal \"1\" count = %d, want 2 (all=%v)", counts[labelRole{"1", "expected"}], counts)
	}
}
