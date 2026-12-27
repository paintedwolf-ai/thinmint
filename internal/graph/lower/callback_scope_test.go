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

func TestProductionCallbackPaths(t *testing.T) {
	for _, s := range []struct{ lang, parameter string }{
		{"js", "hooks"},
		{"ts", "hooks: { accept(n:number): void }"},
	} {
		for _, tc := range []struct {
			name, body           string
			runs, known, partial bool
		}{
			{"direct", "hooks.accept(3)", true, true, false},
			{"alias", "const accept=hooks.accept; accept(3)", true, true, false},
			{"dead", "if(false) hooks.accept(3)", false, true, false},
			{"one arm", "if(enabled()) hooks.accept(3)", true, true, true},
			{"opaque", "pass(hooks)", false, false, false},
			{"recursive", "start(hooks)", false, false, false},
		} {
			t.Run(s.lang+"/"+tc.name, func(t *testing.T) {
				tests := lowerSource(t, map[string]string{
					"notify." + s.lang: `import {enabled, pass} from "events";
export function start(` + s.parameter + `) { ` + tc.body + `; }`,
					"notify.test." + s.lang: `import {test,expect} from "vitest";
import {start} from "./notify";
test("notify",()=>{start({accept(n){expect(n).toBe(3)}})});`,
				})
				if len(tests) != 1 || len(tests[0].Checks) != 1 {
					t.Fatalf("expected one callback check in a single test, got %v", tests)
				}
				g := tests[0]
				c := g.Checks[0]
				runs, known := g.OnModeledPath(c)
				bypass := slices.ContainsFunc(g.Paths, func(p *graph.Path) bool { return !slices.Contains(p.Checks, c) })
				if runs != tc.runs || known != tc.known || (runs && bypass) != tc.partial {
					t.Fatalf("runs %t known %t bypass %t reasons %v", runs, known, bypass, g.Reasons)
				}
			})
		}
	}
}
