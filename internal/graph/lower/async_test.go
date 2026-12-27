package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Exercise a real parser and runner without changing the public registry.
func asyncTest(t *testing.T, ext, helper, body string) *graph.Test {
	t.Helper()
	path := "entry.test." + ext
	base, _ := language.ForPath(path)
	surface := *base
	surface.Unresolved = ""
	source := "import { test as run, expect as check } from '@jest/globals';\nlet state = 0;\n" + helper + "\nrun('sample', async () => { " + body + " })"
	tree, err := syntax.Parse(path, &surface, []byte(source))
	if err != nil || len(tree.Losses()) != 0 {
		t.Fatalf("parse %s: %v", source, err)
	}
	set := frameworks.Builtin()
	p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	tests, open, err := New(p, set, nil).File(tree)
	if err != nil || len(open) != 0 || len(tests) != 1 || tests[0].Framework != "jest" {
		t.Fatalf("registration %s: tests %d, open %d, error %v", source, len(tests), len(open), err)
	}
	return tests[0]
}

func TestEagerAsyncObservation(t *testing.T) {
	const syncFail = "function task() { state = 1; throw 3 }"
	const fail = "async " + syncFail
	const ok = "async function task() { state = 1; return 3 }"
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, helper, before, attempt string
			caught, escapes, open         bool
		}{
			{"synchronous", syncFail, "", "task()", true, false, false},
			{"detached", fail, "", "task()", false, false, true},
			{"await", fail, "", "await task()", true, false, false},
			{"earlier call", fail, "const p = task();", "await p", true, false, false},
			{"return", fail, "", "return task()", false, true, false},
			{"return await", fail, "", "return await task()", true, false, false},
			{"resolved", ok, "", "await task()", false, false, false},
			{"forwarded", fail + " async function forward() { return task() }", "", "await forward()", true, false, false},
			{"finally", "async function task() { try { throw 3 } finally { state = 1 } }", "", "task()", false, false, true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				body := tc.before + "try { " + tc.attempt + "; } catch(e) { check(e).toBe(3) } check(state).toBe(1)"
				g := asyncTest(t, ext, tc.helper, body)
				if g.Incomplete() != tc.open || len(g.Paths) != 1 {
					t.Fatalf("paths %d, reasons %v", len(g.Paths), g.Reasons)
				}
				p := g.Paths[0]
				escapes := slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool { return e.Kind == byThrow && !e.Caught })
				if p.HasCaughtFailure() != tc.caught || escapes != tc.escapes {
					t.Fatalf("caught %v, escapes %v", p.HasCaughtFailure(), escapes)
				}
				if tc.escapes {
					if len(p.Checks) != 0 {
						t.Fatal("execution continued after return")
					}
					return
				}
				want := 1
				if tc.caught {
					want++
				}
				if len(p.Checks) != want {
					t.Fatalf("%d checks", len(p.Checks))
				}
				c := p.Checks[len(p.Checks)-1]
				if !slices.ContainsFunc(c.Operands, func(v *graph.Value) bool { return v.Raw == "1" && v.Line == 3 }) {
					t.Error("missing write from the eager helper")
				}
			})
		}
	}
}

func TestEagerAsyncObservationOfChecks(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, body   string
			open, caught bool
		}{
			{"detached", "verify(41)", true, false},
			{"awaited", "await verify(41)", false, false},
			{"returned", "return verify(41)", false, false},
			{"saved", "const p=verify(41); await p", false, false},
			{"conditional", "const p=verify(41); if (pick) await p", true, false},
			{"created and awaited together", "if (pick) { const p=verify(41); await p }", false, false},
			{"early return", "const p=verify(41); if (pick) return; await p", true, false},
			{"twice on one path", "const p=verify(41); if (pick) return; await p; await p", true, false},
			{"finally", "const p=verify(41); try { if (pick) return } finally { await p }", false, false},
			{"handled", "try { await verify(41) } catch(e){ check(e).toBe(1) }", false, true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := asyncTest(t, ext, "async function verify(x) { check(x).toBe(42) }", tc.body)
				if g.Incomplete() != tc.open || len(g.Paths) == 0 {
					t.Fatalf("paths %d, reasons %v", len(g.Paths), g.Reasons)
				}
				caught, checked, skipped := false, false, false
				for _, p := range g.Paths {
					if len(p.Checks) == 0 {
						skipped = true
						continue
					}
					checked = true
					if p.Checks[0].Line != 3 {
						t.Fatal("lost helper assertion")
					}
					caught = caught || p.HasCaughtFailure()
				}
				if !checked || skipped != (tc.name == "created and awaited together") || caught != tc.caught {
					t.Errorf("checked %t, skipped %t, caught %t", checked, skipped, caught)
				}
			})
		}
	}
}

func TestEagerAsyncOpen(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		const mixed = "async function task(flag) { if (flag) throw 1; return 2 }"
		for _, tc := range []struct {
			name, helper, body string
			open, caught       bool
		}{
			{"mixed", mixed, "try { await task(pick) } catch(e) { check(e).toBe(1) }", false, true},
			{"saved", mixed, "const p=task(pick); try { await p } catch(e) { check(e).toBe(1) }", true, true},
			{"suspended", "async function task() { state = 1; await 0; state = 2; throw 3 }", "try { task() } catch(e){ check(e).toBe(3) }; check(state).toBe(0)", true, false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				g := asyncTest(t, ext, tc.helper, tc.body)
				if g.Incomplete() != tc.open {
					t.Errorf("reasons %v", g.Reasons)
				}
				caught, normal := false, false
				for _, p := range g.Paths {
					caught = caught || p.HasCaughtFailure()
					normal = normal || !p.HasCaughtFailure()
					if !tc.caught && (len(p.Checks) != 1 || !slices.ContainsFunc(p.Checks[0].Operands, func(v *graph.Value) bool { return v.Unknown })) {
						t.Error("claimed a definite state across suspension")
					}
				}
				if caught != tc.caught || !normal {
					t.Errorf("normal %t, caught %t", normal, caught)
				}
			})
		}
	}
}
