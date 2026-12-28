package conformance_test

import (
	"slices"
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
			{name: "without opaque call keeps both candidate handles configured", step: "", wantOK: true},
			{name: "unrelated escape preserves both candidate handles", step: "const g = other.save; mutate(g)", wantOK: true},
			{name: "opaque call on saved ambiguous selection invalidates both candidate handles", step: "const f = rates.load; mutate(f)", wantOK: false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				g := lowered(t, map[string]string{
					"rates." + ext: "export function load(){return 1}",
					"other." + ext: "export function save(){return 2}",
					"rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import * as other from './other'
import {inject,mutate} from 'settings'
test('load',()=>{
 const service=inject()
 const a=jest.spyOn(service,'load').mockReturnValue(5)
 const b=jest.spyOn(rates,'load').mockReturnValue(7)
 ` + tc.step + `
 expect(a()).toBeDefined()
 expect(b()).toBeDefined()
})
`,
				})
				if g.Failed() || len(g.Checks) != 2 {
					t.Fatalf("missing checked uses: failed=%t checks=%d", g.Failed(), len(g.Checks))
				}
				wantVals := []string{"5", "7"}
				labels := []string{"a()", "b()"}
				for i, c := range g.Checks {
					if len(c.Operands) < 1 || c.Operands[0].Origin == nil {
						t.Fatalf("%s: missing checked call origin", labels[i])
					}
					v := c.Operands[0]
					op := v.Origin
					if tc.wantOK {
						if op.Unknown || !op.ConfiguredReturn || len(v.Deps) != 1 || v.Deps[0].Raw != wantVals[i] {
							t.Errorf("%s: expected configured return %s, got op=%+v deps=%+v", labels[i], wantVals[i], op, v.Deps)
						}
					} else if !op.Unknown || op.ConfiguredReturn {
						t.Errorf("%s: expected ambiguous selection escape to invalidate configured return, got op=%+v", labels[i], op)
					}
				}
			})
		}
	}
}

func TestUnpatchedRightReceiverCheckedUse(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, create := range []struct {
			name, left, right string
			inlined           bool
		}{
			{"literal", "{price(n){return n+1}}", "{price(n){return n+2}}", true},
			{"instances", "new LeftStore()", "new RightStore()", false},
			{"classes", "A", "B", false},
		} {
			t.Run(ext+"/"+create.name, func(t *testing.T) {
				t.Parallel()
				build := func(install string) *graph.Test {
					return lowered(t, map[string]string{"store.test." + ext: `import {test,expect,vi} from "vitest";
class LeftStore {price(n){return n+1}}
class RightStore {price(n){return n+2}}
class A {static price(n){return n+1}}
class B {static price(n){return n+2}}
function stub(owner){ vi.spyOn(owner,"price").mockReturnValue(7) }
test("quote",()=>{
 const left=` + create.left + `;
 const right=` + create.right + `;
 ` + install + `
 expect(left.price(5)).toBe(7);
 expect(right.price(5)).toBe(7);
});`})
				}
				baseline := build("")
				patched := build("stub(left);")
				if baseline.Failed() || len(baseline.Checks) != 2 || patched.Failed() || len(patched.Checks) != 2 {
					t.Fatalf("missing checked uses: base=%d patched=%d", len(baseline.Checks), len(patched.Checks))
				}
				baseLeftVal := baseline.Checks[0].Operands[0]
				baseLeftOp := baseLeftVal.Origin
				baseRightVal := baseline.Checks[1].Operands[0]
				baseRightOp := baseRightVal.Origin
				if create.inlined {
					if baseLeftVal.Unknown || baseRightVal.Unknown || baseLeftVal.Raw != "n+1" || baseRightVal.Raw != "n+2" {
						t.Fatalf("baseline literal methods did not resolve distinctly: left=%+v right=%+v", baseLeftVal, baseRightVal)
					}
				} else if baseLeftOp == nil || baseRightOp == nil || baseRightOp.Unknown || baseRightVal.Unknown || baseRightOp.Target == "" || baseLeftOp.Target == "" || baseLeftOp.Target == baseRightOp.Target {
					t.Fatalf("baseline did not positively resolve distinct left/right implementations: left=%+v right=%+v val=%+v", baseLeftOp, baseRightOp, baseRightVal)
				}
				var replacements []*graph.Replacement
				for _, op := range patched.Operations {
					if op.Replacement != nil {
						replacements = append(replacements, op.Replacement)
					}
				}
				if len(replacements) != 1 {
					t.Fatalf("got %d replacements, want 1", len(replacements))
				}
				replacement := replacements[0]
				leftVal := patched.Checks[0].Operands[0]
				leftOp := leftVal.Origin
				rightVal := patched.Checks[1].Operands[0]
				rightOp := rightVal.Origin
				if leftOp == nil || !leftOp.ConfiguredReturn || !slices.Contains(replacement.Answered, leftOp) || !slices.ContainsFunc(leftVal.Deps, func(d *graph.Value) bool { return d != nil && d.Raw == "7" }) {
					t.Fatalf("left positive control did not receive configured return 7: op=%+v deps=%+v rep=%+v", leftOp, leftVal.Deps, replacement)
				}
				if create.inlined {
					if rightVal.Unknown || rightVal.Raw != "n+2" || rightOp != nil {
						t.Fatalf("right literal method diverged from baseline: val=%+v op=%+v", rightVal, rightOp)
					}
				} else {
					if rightOp == nil || rightOp.Unknown || rightVal.Unknown || rightOp.ConfiguredReturn || rightOp.Target != baseRightOp.Target || rightOp.Target == baseLeftOp.Target {
						t.Fatalf("right call origin diverged from unpatched baseline: got=%+v base=%+v left=%+v", rightOp, baseRightOp, baseLeftOp)
					}
					if slices.Contains(replacement.Answered, rightOp) || slices.Contains(replacement.Possible, rightOp) {
						t.Errorf("unpatched right receiver linked to left replacement: %+v", replacement)
					}
				}
				if len(replacement.Possible) != 0 {
					t.Errorf("unexpected possible replacement links: %+v", replacement.Possible)
				}
				if slices.ContainsFunc(rightVal.Deps, func(d *graph.Value) bool { return d != nil && d.Raw == "7" }) {
					t.Errorf("right checked value inherited left configured dependency 7: %+v", rightVal.Deps)
				}
			})
		}
	}
}
