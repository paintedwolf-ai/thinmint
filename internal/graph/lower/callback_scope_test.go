package lower_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func onPath(test *graph.Test, c *graph.Check) bool {
	return slices.ContainsFunc(test.Paths, func(p *graph.Path) bool { return slices.Contains(p.Checks, c) })
}

func TestCallbackCheckReach(t *testing.T) {
	for _, tc := range []struct {
		name, file, src, owner string
		ran, idle              bool
	}{
		{"deferred in unused function", "guard_test.go", `package p
import "testing"
func TestGuard(t *testing.T) {
	guard := func(n int) { defer func(){ if n == 0 {t.Error(n)} }() }
	_ = guard
}`, "TestGuard", false, true},
		{"deferred on one branch", "guard_test.go", `package p
import ("testing"; "os")
func TestGuard(t *testing.T) {
	guard := func(n int) { defer func(){ if n == 0 {t.Error(n)} }() }
	t.Run("maybe", func(t *testing.T){ if os.Getenv("RUN") != "" {guard(len(os.Args))} })
}`, "TestGuard/maybe", true, false},
		{"unused", "test_guard.py", "def test_guard():\n    def guard(n):\n        assert n > 0\n", "test_guard", false, true},
		{"passed to external code", "test_guard.py", "import sink\ndef test_guard():\n    def guard(n):\n        assert n > 0\n    sink.use(guard)\n", "test_guard", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found := false
			for _, test := range lowerSource(t, map[string]string{tc.file: tc.src}) {
				if test.Name != tc.owner {
					if len(test.Checks) != 0 {
						t.Errorf("unexpected check in %s", test.Name)
					}
					continue
				}
				found = true
				if len(test.Checks) != 1 {
					t.Fatalf("%s has %d checks", tc.owner, len(test.Checks))
				}
				c := test.Checks[0]
				idle := false
				for _, r := range test.Regions {
					if !slices.Contains(r.Checks, c) {
						continue
					}
					for ; r != nil; r = r.Parent {
						idle = idle || r.Kind == "uninvoked"
					}
				}
				if ran := onPath(test, c); ran != tc.ran || idle != tc.idle {
					t.Errorf("on path %t, known idle %t", ran, idle)
				}
			}
			if !found {
				t.Fatalf("missing %s", tc.owner)
			}
		})
	}
}
