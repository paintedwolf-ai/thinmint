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
	roles := map[string]string{}
	for _, e := range rep.Entities {
		if e.Kind == "Value" {
			roles[e.Label] = e.Role
		}
	}
	if roles["2"] != "parameter" {
		t.Errorf("key value role = %q, want %q (all=%v)", roles["2"], "parameter", roles)
	}
	if roles["10"] != "parameter" {
		t.Errorf("item value role = %q, want %q (all=%v)", roles["10"], "parameter", roles)
	}
	if roles["1"] == "parameter" {
		t.Errorf("non-parameter expected literal got role %q (all=%v)", roles["1"], roles)
	}
}
