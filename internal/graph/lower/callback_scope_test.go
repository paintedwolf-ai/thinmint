package lower_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func onPath(test *graph.Test, c *graph.Check) bool {
	return slices.ContainsFunc(test.Paths, func(p *graph.Path) bool { return slices.Contains(p.Checks, c) })
}

func TestChildContinuation(t *testing.T) {
	for _, tc := range []struct {
		body    string
		resumes bool
	}{
		{"os.Exit(1)", false},
		{"os.Exit(0)", false},
		{"os.Exit(len(os.Args))", false},
		{"if enabled {os.Exit(1)}", false},
		{"if enabled {t.Fatal()}", true},
		{"t.Fatal()", true},
		{"os := quiet{}; os.Exit(1)", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			tests := lowerSource(t, map[string]string{"case_test.go": `package sample
import ("testing"; "os")
type quiet struct{}
func (quiet) Exit(int) {}
func TestTop(t *testing.T){
 enabled := os.Getenv("enabled") != ""
 if testing.Verbose(){t.Error("before")}
 t.Run("child",func(t *testing.T){ ` + tc.body + ` })
 if enabled {
    if testing.Short(){t.Error("later")}
 }
}`})
			if len(tests) != 2 {
				t.Fatalf("got %d tests", len(tests))
			}
			parent := tests[0]
			if parent.Name != "TestTop" {
				parent = tests[1]
			}
			if len(parent.Checks) != 2 {
				t.Fatalf("got %d parent checks", len(parent.Checks))
			}
			if on, known := parent.OnModeledPath(parent.Checks[0]); !known || !on {
				t.Error("lost the check before registration")
			}
			if on, known := parent.OnModeledPath(parent.Checks[1]); known != tc.resumes || on != tc.resumes {
				t.Errorf("later check: on=%v known=%v", on, known)
			}
		})
	}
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
