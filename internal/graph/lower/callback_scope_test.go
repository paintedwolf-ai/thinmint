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

func TestWrapperContinuation(t *testing.T) {
	for _, tc := range []struct {
		name, action string
		on, known    bool
	}{
		{"direct failure", "t.FailNow()", false, true},
		{"caught panic", `assert.Panics(t, func() { panic("stop") })`, true, true},
		{"retry", `first := true
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		if first {
			first = false
			assert.New(c).FailNow("not ready")
		}
	}, 1000000000, 10000000)`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tests := lowerSource(t, map[string]string{
				"retry_test.go": `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestRetry(t *testing.T) {
	assert.True(t, true)
	` + tc.action + `
	assert.Equal(t, 1, 1)
}`,
			})
			if len(tests) != 1 || len(tests[0].Checks) < 2 {
				t.Fatalf("missing test or checks: %v", tests)
			}
			test := tests[0]
			if on, known := test.OnModeledPath(test.Checks[0]); !on || !known {
				t.Error("lost the earlier check")
			}
			last := test.Checks[len(test.Checks)-1]
			if on, known := test.OnModeledPath(last); last.Kind != "equal" || on != tc.on || known != tc.known {
				t.Errorf("final %s on path %t, known %t", last.Kind, on, known)
			}
			if early, known := test.AllPathsExitBefore(last); known != tc.known || early != (tc.known && !tc.on) {
				t.Errorf("all paths exit early %t, known %t", early, known)
			}
		})
	}
}

func TestOpenCallbackCapture(t *testing.T) {
	tests := lowerSource(t, map[string]string{
		"retry_test.go": `package p
import (
	"testing"
	"github.com/stretchr/testify/assert"
)
func TestRetry(t *testing.T) {
	first := true
	build := func() func(*assert.CollectT) {
		assert.True(t, first)
		return func(c *assert.CollectT) {
			if first {
				first = false
				assert.False(t, first)
				assert.New(c).FailNow("not ready")
			}
		}
	}
	assert.EventuallyWithT(t, build(), 1000000000, 10000000)
	assert.Equal(t, false, first)
}`,
	})
	if len(tests) != 1 {
		t.Fatalf("got %d tests", len(tests))
	}
	test := tests[0]
	if len(test.Checks) != 4 {
		t.Fatalf("want one factory, nested, wrapper and final check, got %d", len(test.Checks))
	}
	factory, nested, wrapper, final := test.Checks[0], test.Checks[1], test.Checks[2], test.Checks[3]
	if on, known := test.OnModeledPath(factory); !on || !known {
		t.Error("the callback expression must run")
	}
	if !onPath(test, nested) || !slices.ContainsFunc(test.Unknowns, func(u *graph.Unknown) bool {
		return u.Site == wrapper.Span && u.MayExit && u.MayCheck
	}) {
		t.Error("missing nested check or wrapper uncertainty")
	}
	if len(final.Operands) != 2 || !final.Operands[0].Unknown {
		t.Error("the callback may have written the captured value")
	}
}

func TestCallbackArgumentOrder(t *testing.T) {
	for _, tc := range []struct {
		name, call string
		built      bool
	}{
		{"later exit", "assert.EventuallyWithT(t, build(), stop(), 1)", true},
		{"earlier exit", "assert.EventuallyWithT(handle(), build(), 10, 1)", false},
		{"deferred later", "defer assert.EventuallyWithT(t, build(), stop(), 1)", true},
		{"deferred earlier", "defer assert.EventuallyWithT(handle(), build(), 10, 1)", false},
		{"receiver", "assert.New(handle()).EventuallyWithT(build(), 10, 1)", false},
		{"deferred receiver", "defer assert.New(handle()).EventuallyWithT(build(), 10, 1)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tests := lowerSource(t, map[string]string{
				"order_test.go": `package p
import (
	"testing"
	"time"
	"github.com/stretchr/testify/assert"
)
func TestOrder(t *testing.T) {
	build := func() func(*assert.CollectT) {
		assert.Equal(t, 1, 1)
		return func(c *assert.CollectT) { assert.False(t, false) }
	}
	stop := func() time.Duration { t.FailNow(); return 0 }
	handle := func() *testing.T { t.FailNow(); return t }
	_, _ = stop, handle
	` + tc.call + `
	assert.NotNil(t, t)
}`,
			})
			if len(tests) != 1 {
				t.Fatalf("got %d tests", len(tests))
			}
			test := tests[0]
			built := false
			for _, c := range test.Checks {
				if onPath(test, c) {
					if c.Kind != "equal" || built {
						t.Errorf("unexpected check on a path: %s", c.Expr)
					}
					built = true
				}
			}
			if built != tc.built || len(test.Paths) != 1 || test.Paths[0].IsSuccessful() {
				t.Errorf("factory visited %t, paths %v", built, test.Paths)
			}
		})
	}
}

func TestCallbackAttemptCompletion(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			action string
			direct bool
		}{
			{"attempt()", true},
			{"await vi.waitFor(attempt)", false},
			{"await waitFor(attempt)", false},
			{"await page(attempt).toPass({timeout: 500})", false},
		} {
			t.Run(ext+"/"+tc.action, func(t *testing.T) {
				tests := lowerSource(t, map[string]string{"unit.test." + ext: `import {test, expect, vi} from "vitest"
import {waitFor} from "@testing-library/dom"
import {expect as page} from "@playwright/test"
test('attempt', async () => {
	let first = true
	const attempt = () => { if (first) { first = false; throw 3 } }
	` + tc.action + `
	expect(first).toBe(false)
})`})
				if len(tests) != 1 || len(tests[0].Checks) == 0 {
					t.Fatalf("missing test or check: %v", tests)
				}
				g := tests[0]
				last := g.Checks[len(g.Checks)-1]
				if early, known := g.AllPathsExitBefore(last); last.Kind != "identity" || early != tc.direct || known != tc.direct {
					t.Errorf("last check %s, early exit %t, known %t", last.Expr, early, known)
				}
				if !tc.direct && (len(g.Checks) != 2 || !g.Incomplete()) {
					t.Errorf("missing wrapper or uncertainty: checks %d gaps %v", len(g.Checks), g.Unknowns)
				}
			})
		}
	}
}

func TestCallbackOptionEvaluation(t *testing.T) {
	for _, tc := range []struct {
		name, call     string
		built, started bool
	}{
		{"throwing key", "vi.waitFor(attempt, {[stop()]:build()})", false, false},
		{"throwing value", "vi.waitFor(attempt, {[build()]:stop()})", true, false},
		{"earlier spread", "vi.waitFor(attempt, {...stop(), timeout:build()})", false, false},
		{"first projected", "vi.waitFor(attempt, {timeout:build(), interval:stop()})", true, false},
		{"last projected", "vi.waitFor(attempt, {interval:stop(), timeout:build()})", false, false},
		{"unclaimed first", "waitFor(attempt, {other:stop(), interval:build()})", false, false},
		{"chain", "page(attempt).toPass({timeout:build(), intervals:stop()})", true, false},
		{"chain reversed", "page(attempt).toPass({intervals:stop(), timeout:build()})", false, false},
		{"completed", "vi.waitFor(attempt, {interval:1, timeout:build()})", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tests := lowerSource(t, map[string]string{"options.test.ts": `import {test, expect, vi} from "vitest"
import {waitFor} from "@testing-library/dom"
import {expect as page} from "@playwright/test"
test("options", async () => {
 const build = () => { expect(1).toStrictEqual(1); return 100 }
 const stop = () => { throw 3 }
 const attempt = () => { expect(2).toStrictEqual(2) }
 await ` + tc.call + `
})`})
			if len(tests) != 1 {
				t.Fatalf("want one test, got %d", len(tests))
			}
			g := tests[0]
			seen := map[int]int{}
			for _, c := range g.Checks {
				if onPath(g, c) {
					seen[c.Span.Line]++
				}
			}
			if (seen[5] == 1) != tc.built || seen[5] > 1 || (seen[7] == 1) != tc.started || seen[7] > 1 || (seen[8] == 1) != tc.started || seen[8] > 1 {
				t.Errorf("on-path checks by line %v, want build %t, attempt and wrapper %t", seen, tc.built, tc.started)
			}
		})
	}
}

func TestCallbackAttemptExit(t *testing.T) {
	for _, tc := range []struct {
		action string
		direct bool
	}{
		{"attempt()", true},
		{"vi.waitFor(attempt)", false},
		{"await vi.waitFor(attempt)", false},
	} {
		t.Run(tc.action, func(t *testing.T) {
			tests := lowerSource(t, map[string]string{"exit.test.js": `import {test, expect, vi} from "vitest"
test("scope",async ()=>{
 const attempt = () => {
   try { throw 2 } catch { expect(true).toBe(true) }
   throw 3
 }
 try { ` + tc.action + ` } catch { expect(3).toBe(3) }
})`})
			if len(tests) != 1 {
				t.Fatalf("want one test, got %d", len(tests))
			}
			g := tests[0]
			inner, outer, possible := false, false, false
			for _, p := range g.Paths {
				for _, x := range p.Exits {
					if !x.Caught || x.Handler == nil {
						continue
					}
					inner = inner || x.Span.Line == 4 && !x.Implicit
					outer = outer || x.Span.Line == 5 && !x.Implicit
					possible = possible || x.Span.Line == 7 && x.Implicit
				}
			}
			if !inner || outer != tc.direct || !tc.direct && !possible {
				t.Errorf("caught inside %t, caller got explicit throw %t, possible wrapper exit %t", inner, outer, possible)
			}
		})
	}
}

func TestCollectionEntryEvaluation(t *testing.T) {
	for _, tc := range []struct {
		key, value string
		built      bool
	}{
		{"[stop()]", "build()", false},
		{"[build()]", "stop()", true},
		{"timeout", "build()", true},
	} {
		t.Run(tc.key, func(t *testing.T) {
			tests := lowerSource(t, map[string]string{"options.test.js": `import {test,expect} from "vitest"
test("entry",()=>{
 const build = () => { expect(1).toStrictEqual(1); return 100 }
 const stop = () => { throw 3 }
 const options = { ` + tc.key + `:` + tc.value + ` }
})`})
			if len(tests) != 1 {
				t.Fatalf("want one test, got %d", len(tests))
			}
			g := tests[0]
			n := 0
			for _, c := range g.Checks {
				if onPath(g, c) {
					n++
				}
			}
			if n > 1 || (n == 1) != tc.built {
				t.Errorf("expected build visited %v, got %d checks", tc.built, n)
			}
		})
	}
}

func TestAttemptTermination(t *testing.T) {
	for _, tc := range []struct {
		stop     string
		terminal bool
	}{
		{`assert.New(c).FailNow("later")`, false},
		{"os.Exit(1)", true},
	} {
		t.Run(tc.stop, func(t *testing.T) {
			tests := lowerSource(t, map[string]string{"attempt_test.go": `package p
import ("testing"; "os"; "github.com/stretchr/testify/assert")
func TestAttempt(t *testing.T) {
 _ = os.Args
 assert.EventuallyWithT(t,func(c *assert.CollectT) {
   ` + tc.stop + `
 },1000000000,100000000)
 assert.Equal(t,1,1)
}`})
			if len(tests) != 1 {
				t.Fatalf("want one test, got %d", len(tests))
			}
			g := tests[0]
			atStop := func(x *graph.Exit) bool { return x.Certain && !x.Caught && x.Span.Line == 6 }
			if !slices.ContainsFunc(g.Exits, atStop) {
				t.Fatal("missing explicit transfer inside the attempt")
			}
			terminal := slices.ContainsFunc(g.Paths, func(p *graph.Path) bool { return slices.ContainsFunc(p.Exits, atStop) })
			if terminal != tc.terminal {
				t.Errorf("attempt terminated an outer path: %v", terminal)
			}
		})
	}
}
