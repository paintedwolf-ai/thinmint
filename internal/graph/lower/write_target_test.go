package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestErasedWriteTargets(t *testing.T) {
	for _, surface := range []string{"ts", "tsx"} {
		for _, tc := range []struct {
			expression, read string
			before           bool
		}{
			{"++items[0]", "items[0]", false},
			{"++items[0]!", "items[0]", false},
			{"items[0]!++", "items[0]", true},
			{"box.n += 3", "box.n", false},
			{"(box as any).n = 3", "box.n", false},
			{"(box satisfies {n:number})['n'] += 3", "box.n", false},
			{"(items as number[])[0] = 3", "items[0]", false},
			{"items[0] = 3", "(items as number[])[0]", false},
			{"alias[0] = 3", "items[0]", false},
			{"(box.n as number) += 3", "box.n", false},
			{"(n satisfies number) = 3", "n", false},
			{"(n!)!++", "n", true},
		} {
			t.Run(surface+"/"+tc.expression, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it, expect} from 'vitest'
it('update', () => {
  const items = [1], box = {n: 1}
  const alias = items as number[]
  let n = 1
  const old = `+tc.read+`
  const result = (`+tc.expression+`)
  expect(result).toBe(`+tc.read+`)
  expect(result).toBe(old)
})`)
				if len(g.Checks) != 2 || len(g.Checks[0].Operands) != 2 || len(g.Checks[1].Operands) != 2 {
					t.Fatalf("expected two comparisons, got %+v", g.Checks)
				}
				now, old := g.Checks[0].Operands, g.Checks[1].Operands
				updated := now[0] == now[1] || now[1].Kind == "member" && slices.Contains(now[1].Deps, now[0])
				if updated == tc.before || (old[0] == old[1]) != tc.before {
					t.Errorf("result matches updated value %t, original %t", updated, old[0] == old[1])
				}
			})
		}
	}
}

func TestRuntimeConversionKeepsDistinctResult(t *testing.T) {
	g := branchTest(t, "rs", "src/lib.rs", `#[test] fn convert() {
    let n = 257u16;
    let narrowed = n as u8;
    assert_eq!(narrowed as u16, n);
}`)
	if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
		t.Fatalf("checks %v", g.Checks)
	}
	left, right := g.Checks[0].Operands[0], g.Checks[0].Operands[1]
	if left == right || !graph.ValueDependsOn(left, right) {
		t.Error("runtime conversion must produce a new value derived from the original")
	}
}

func TestDestructuredWriteTargets(t *testing.T) {
	for _, surface := range []string{"ts", "tsx"} {
		for _, write := range []string{"[n!] = [saved]", "{key: n!} = {key: saved}"} {
			t.Run(surface+"/"+write, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it, expect} from 'vitest'
it('recover', () => {
  const saved = 7
  let n = 0;
  (`+write+`)
  expect(n).toBe(saved)
})`)
				if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 || g.Checks[0].Operands[0] != g.Checks[0].Operands[1] {
					t.Errorf("did not store the unpacked value")
				}
			})
		}
	}
}

func TestUnsupportedWriteTargets(t *testing.T) {
	for _, surface := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			statement     string
			open, reached bool
		}{
			{"(x, y) = saved", true, false},
			{"(f()) = saved", true, false},
			{"(f()) += saved", true, false},
			{"return; (x, y) = saved", false, false},
			{"x = saved", false, true},
		} {
			t.Run(surface+"/"+tc.statement, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it,expect} from 'vitest'
it("write",()=>{
  let x=0,y=2; const saved=1;
  `+tc.statement+`;
  expect(x).toBe(saved)
})`)
				if g.Unread() {
					t.Fatal("lost the declaration while binding a target")
				}
				open := false
				for _, u := range g.Unknowns {
					if u.Site.Line == 4 && u.Reason != "" && u.Call == nil {
						open = true
					}
				}
				if open != tc.open {
					t.Errorf("unexpected target uncertainty %v", g.Unknowns)
				}
				if len(g.Checks) != 1 {
					t.Fatalf("checks %d", len(g.Checks))
				}
				check := g.Checks[0]
				if on, known := g.OnModeledPath(check); known == tc.open || on != tc.reached {
					t.Errorf("following check on path %t, known %t", on, known)
				}
				if tc.reached && (len(check.Operands) != 2 || check.Operands[0] != check.Operands[1]) {
					t.Error("assignment lost the saved value")
				}
			})
		}
	}
}

func TestWriteMayTransferToHandler(t *testing.T) {
	for _, surface := range []string{"js", "ts", "tsx"} {
		for _, statement := range []string{"x = 1", "(x, y) = 1"} {
			for _, site := range []string{"inline", "helper"} {
				t.Run(surface+"/"+statement+"/"+site, func(t *testing.T) {
					body := "let x = 0, y = 0; " + statement
					helper := ""
					if site == "helper" {
						helper = "function assign() { " + body + " }"
						body = "assign()"
					}
					g := branchTest(t, surface, "unit.test."+surface, `import {it, expect} from 'vitest'
`+helper+`
it('catch', () => {
  try { `+body+` } catch (e) { expect(1).toBe(1) }
})`)
					if g.Failed() || g.Unread() || len(g.Checks) != 1 {
						t.Fatalf("lost catch evidence, got %d checks", len(g.Checks))
					}
					certain := statement == "x = 1"
					if on, known := g.OnModeledPath(g.Checks[0]); known != certain || on {
						t.Errorf("catch check on path %t, known %t", on, known)
					}
					if (len(g.Unknowns) == 0) != certain {
						t.Errorf("unexpected gaps %v", g.Unknowns)
					}
				})
			}
		}
	}
}

func TestIterationWriteTargets(t *testing.T) {
	for _, surface := range []string{"ts", "tsx"} {
		for _, clause := range []string{"[n] of [[saved]]", "[n!] of [[saved]]", "{key: n} of [{key: saved}]", "{key: n!} of [{key: saved}]"} {
			t.Run(surface+"/"+clause, func(t *testing.T) {
				g := branchTest(t, surface, "unit.test."+surface, `import {it, expect} from 'vitest'
it('unpack', () => {
  const saved = 7
  let n = 0
  for (`+clause+`) { expect(n).toBe(saved) }
})`)
				if len(g.Unknowns) != 0 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
					t.Fatalf("checks %d, gaps %v", len(g.Checks), g.Unknowns)
				}
				got, want := g.Checks[0].Operands[0], g.Checks[0].Operands[1]
				if got != want {
					t.Errorf("did not store the loop element: %v vs %v", got, want)
				}
			})
		}
	}
}
