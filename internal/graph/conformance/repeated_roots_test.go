package conformance_test

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestMutationThroughRepeatedArguments(t *testing.T) {
	const setup = `import "testing"
type Pair struct{ A int }
func value() int { return 1 }
func TestState(t *testing.T) {
	s := Pair{A: value()}
`
	for _, tc := range []struct{ name, body, read, writer string }{
		{"copies", "send(s, s)", "s.A", ""},
		{"copy before address", "send(s, &s, s)", "s.A", "send"},
		{"address before copy", "send(&s, s, s)", "s.A", "send"},
		{"nested address", "send(s, []any{&s}, s)", "s.A", "send"},
		{"repeated pointer", "p := &s; send(p, p)", "s.A", "send"},
		{"saved", "a := s.A; p := &s; send(p, p)", "a", ""},
		{"read callback", "send(s, func(){ _ = s }, s)", "s.A", ""},
		{"write callback", "send(s, func(){ s.A = 3 }, s)", "s.A", "send"},
		{"later writer", "p := &s; send(p, p); s.A = value(); next(p)", "s.A", "next"},
		{"later unrelated", "p := &s; send(p, p); s.A = value(); next(&Pair{})", "s.A", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := lowered(t, golang(setup+tc.body+"; if "+tc.read+" != 1 { t.Fatal() }\n}\n"))
			if len(x.Checks) != 1 || len(x.Checks[0].Operands) != 2 || len(x.Cost.Limits) != 0 {
				t.Fatalf("checks %v, limits %v", x.Checks, x.Cost.Limits)
			}
			v := x.Checks[0].Operands[0]
			writer := ""
			if v.PossibleWriter != nil {
				writer = v.PossibleWriter.Name
			}
			if writer != tc.writer || v.Unknown != (tc.writer != "") {
				t.Fatalf("unknown %t, possible writer %q, want writer %q", v.Unknown, writer, tc.writer)
			}
			if tc.writer == "" && (v.Origin == nil || v.Origin.Name != "value") {
				t.Fatal("lost original producer")
			}
		})
	}
}

// Triple both the number of captured fields and callbacks. Rewalking every
// field for every callback adds quadratic cost outside the work budget.
func TestSharedCaptureCost(t *testing.T) {
	measure := func(n int) float64 {
		files := python("class Box:\n    pass\ndef test_box():\n    box = Box()\n" +
			repeat(n, "    box.a# = #\n") +
			"    install(" + strings.Repeat("lambda: box,", n) + ")\n" +
			strings.Repeat("    dispatch()\n", 8) + "    assert box.a0 == 0\n")
		return testing.AllocsPerRun(3, func() {
			x := lowered(t, files)
			if len(x.Checks) != 1 || len(x.Cost.Limits) != 0 || !x.Checks[0].Operands[0].Unknown {
				t.Fatalf("checks %v, limits %v", x.Checks, x.Cost.Limits)
			}
		})
	}
	small, large := measure(64), measure(192)
	t.Logf("allocations %.0f → %.0f", small, large)
	if large > 4*small {
		t.Errorf("tripling shared captures took %.1fx the allocations", large/small)
	}
}

func TestOpaqueCallOnSavedAmbiguousSelection(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name   string
			step   string
			wantOK bool
		}{
			{name: "without opaque call keeps configured answer", step: "", wantOK: true},
			{name: "opaque call on saved ambiguous selection invalidates spy", step: "const f = rates.load; mutate(f)", wantOK: false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				g := lowered(t, map[string]string{
					"rates." + ext: "export function load(){return 1}",
					"rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import {inject,mutate} from 'settings'
test('load',()=>{
 const service=inject()
 const a=jest.spyOn(service,'load').mockReturnValue(5)
 const b=jest.spyOn(rates,'load').mockReturnValue(7)
 ` + tc.step + `
 expect(b()).toBeDefined()
})
`,
				})
				if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) < 1 {
					t.Fatalf("missing checked use: failed=%t checks=%d", g.Failed(), len(g.Checks))
				}
				v := g.Checks[0].Operands[0]
				op := v.Origin
				if op == nil {
					t.Fatal("missing checked call origin")
				}
				if tc.wantOK {
					if op.Unknown || !op.ConfiguredReturn || len(v.Deps) != 1 || v.Deps[0].Raw != "7" {
						t.Fatalf("expected configured return 7, got op=%+v deps=%+v", op, v.Deps)
					}
				} else if !op.Unknown || op.ConfiguredReturn {
					t.Fatalf("expected opaque call on saved selection to invalidate configured return, got op=%+v", op)
				}
			})
		}
	}
}

func TestUnpatchedRightReceiverCheckedUse(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, create := range []struct{ name, left, right string }{
			{"literal", "{price(n){return n+1}}", "{price(n){return n+1}}"},
			{"instances", "new Store()", "new Store()"},
			{"classes", "A", "B"},
		} {
			t.Run(ext+"/"+create.name, func(t *testing.T) {
				t.Parallel()
				build := func(install string) *graph.Test {
					return lowered(t, map[string]string{"store.test." + ext: `import {test,expect,vi} from "vitest";
class Store {price(n){return n+1}}
class A {static price(n){return n+1}}
class B {static price(n){return n+1}}
function stub(owner){ vi.spyOn(owner,"price").mockReturnValue(7) }
test("quote",()=>{
 const left=` + create.left + `;
 const right=` + create.right + `;
 ` + install + `
 expect(right.price(5)).toBe(6);
});`})
				}
				baseline := build("")
				patched := build("stub(left);")
				if baseline.Failed() || len(baseline.Checks) != 1 || patched.Failed() || len(patched.Checks) != 1 {
					t.Fatalf("missing checked use")
				}
				var replacement *graph.Replacement
				for _, op := range patched.Operations {
					if op.Replacement != nil {
						replacement = op.Replacement
					}
				}
				if replacement == nil || len(replacement.Answered) != 0 || len(replacement.Possible) != 0 {
					t.Fatalf("expected unpatched right receiver to avoid replacement, got %+v", replacement)
				}
				baseVal := baseline.Checks[0].Operands[0]
				gotVal := patched.Checks[0].Operands[0]
				if gotVal.Unknown != baseVal.Unknown || gotVal.Kind != baseVal.Kind || gotVal.Raw != baseVal.Raw {
					t.Fatalf("right checked value diverged from baseline: got=(kind=%q raw=%q unknown=%t) base=(kind=%q raw=%q unknown=%t)",
						gotVal.Kind, gotVal.Raw, gotVal.Unknown, baseVal.Kind, baseVal.Raw, baseVal.Unknown)
				}
				baseOp := baseVal.Origin
				gotOp := gotVal.Origin
				if (baseOp == nil) != (gotOp == nil) {
					t.Fatalf("right call origin presence diverged from baseline: got=%+v base=%+v", gotOp, baseOp)
				}
				if gotOp != nil && (gotOp.Name != baseOp.Name || gotOp.Target != baseOp.Target || gotOp.ConfiguredReturn || gotOp.Unknown != baseOp.Unknown) {
					t.Fatalf("right call origin diverged from unpatched baseline: got=%+v base=%+v", gotOp, baseOp)
				}
			})
		}
	}
}
