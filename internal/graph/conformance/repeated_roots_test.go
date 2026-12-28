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
			{name: "without opaque call keeps candidate handles configured", step: "", wantOK: true},
			{name: "saved ambiguous selection without escape keeps candidate handles configured", step: "const f = rates.load", wantOK: true},
			{name: "saved ambiguous selection plus unrelated escape keeps candidate handles configured", step: "const f = rates.load; const g = other.save; mutate(g)", wantOK: true},
			{name: "unrelated escape preserves candidate handles", step: "const g = other.save; mutate(g)", wantOK: true},
			{name: "opaque call on saved ambiguous selection invalidates candidate handles", step: "const f = rates.load; mutate(f)", wantOK: false},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				g := lowered(t, map[string]string{
					"rates." + ext: "export function load(){return 1}",
					"other." + ext: "export function save(){return 2}",
					"third." + ext: "export function keep(){return 3}",
					"rates.test." + ext: `import {test,expect,jest} from '@jest/globals'
import * as rates from './rates'
import * as other from './other'
import * as third from './third'
import {inject,mutate} from 'settings'
test('load',()=>{
 const service=inject()
 const a=jest.spyOn(service,'load').mockReturnValue(5)
 const b=jest.spyOn(rates,'load').mockReturnValue(7)
 const c=jest.spyOn(third,'keep').mockReturnValue(9)
 ` + tc.step + `
 expect(a()).toBeDefined()
 expect(b()).toBeDefined()
 expect(c()).toBeDefined()
})
`,
				})
				if g.Failed() || len(g.Checks) != 3 {
					t.Fatalf("missing checked uses: failed=%t checks=%d", g.Failed(), len(g.Checks))
				}
				wantVals := []string{"5", "7", "9"}
				labels := []string{"a()", "b()", "c()"}
				for i, c := range g.Checks {
					if len(c.Operands) < 1 || c.Operands[0].Origin == nil {
						t.Fatalf("%s: missing checked call origin", labels[i])
					}
					v := c.Operands[0]
					op := v.Origin
					// c() is a simultaneously unaffected target across every case.
					keepConfigured := tc.wantOK || i == 2
					if keepConfigured {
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
			name, left, right   string
			leftDecl, rightDecl string
			leftRaw, rightRaw   string
			inlined, sameTarget bool
		}{
			{"literal", "{price(n){return n+1}}", "{price(n){return n+2}}", "", "", "n+1", "n+2", true, false},
			{"literal-same", "{price(n){return n+1}}", "{price(n){return n+1}}", "", "", "n+1", "n+1", true, false},
			{"same-class", "new Store()", "new Store()", "Store", "Store", "", "", false, true},
			{"instances", "new LeftStore()", "new RightStore()", "LeftStore", "RightStore", "", "", false, false},
			{"classes", "A", "B", "A", "B", "", "", false, false},
		} {
			for _, dir := range []struct {
				name       string
				install    string
				patchedIdx int
			}{
				{"stub-left", "stub(left);", 0},
				{"stub-right", "stub(right);", 1},
			} {
				t.Run(ext+"/"+create.name+"/"+dir.name, func(t *testing.T) {
					t.Parallel()
					const stubLine = 7
					build := func(install string) *graph.Test {
						return lowered(t, map[string]string{"store.test." + ext: `import {test,expect,vi} from "vitest";
class Store {price(n){return n+1}}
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
					patched := build(dir.install)
					if baseline.Failed() || len(baseline.Checks) != 2 || patched.Failed() || len(patched.Checks) != 2 {
						t.Fatalf("missing checked uses: base=%d patched=%d", len(baseline.Checks), len(patched.Checks))
					}
					baseVals := [2]*graph.Value{baseline.Checks[0].Operands[0], baseline.Checks[1].Operands[0]}
					baseOps := [2]*graph.Operation{baseVals[0].Origin, baseVals[1].Origin}
					wantRaws := [2]string{create.leftRaw, create.rightRaw}
					wantDecls := [2]string{create.leftDecl, create.rightDecl}
					if create.inlined {
						for i := range 2 {
							if baseVals[i].Unknown || baseVals[i].Raw != wantRaws[i] {
								t.Fatalf("baseline literal[%d] did not resolve to %q: val=%+v", i, wantRaws[i], baseVals[i])
							}
						}
					} else {
						for i := range 2 {
							wantStable := "store.test." + ext + "#" + wantDecls[i] + "#price/1"
							if baseOps[i] == nil || baseOps[i].Unknown || baseVals[i].Unknown || baseOps[i].Target == "" || baseOps[i].StableTarget != wantStable {
								t.Fatalf("baseline[%d] did not anchor to %q: op=%+v val=%+v", i, wantStable, baseOps[i], baseVals[i])
							}
						}
						if baseOps[0] == baseOps[1] {
							t.Fatalf("baseline left and right must be distinct operations")
						}
						if (baseOps[0].Target == baseOps[1].Target) != create.sameTarget {
							t.Fatalf("baseline target equality = %v, want %v (left=%q right=%q)", baseOps[0].Target == baseOps[1].Target, create.sameTarget, baseOps[0].Target, baseOps[1].Target)
						}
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
					pIdx, uIdx := dir.patchedIdx, 1-dir.patchedIdx
					patchedVal, unpatchedVal := patched.Checks[pIdx].Operands[0], patched.Checks[uIdx].Operands[0]
					patchedOp, unpatchedOp := patchedVal.Origin, unpatchedVal.Origin

					if patchedOp == nil || !patchedOp.ConfiguredReturn || !slices.Equal(replacement.Answered, []*graph.Operation{patchedOp}) {
						t.Fatalf("patched side did not match exact replacement.Answered: op=%+v rep=%+v", patchedOp, replacement)
					}
					if !slices.ContainsFunc(patchedVal.Deps, func(d *graph.Value) bool { return d != nil && d.Raw == "7" && d.Span.Line == stubLine }) {
						t.Fatalf("patched side missing configured return 7 from stub line %d: deps=%+v", stubLine, patchedVal.Deps)
					}
					if create.inlined {
						if unpatchedVal.Unknown || unpatchedVal.Raw != wantRaws[uIdx] || unpatchedOp != nil {
							t.Fatalf("unpatched literal side diverged from baseline: val=%+v op=%+v", unpatchedVal, unpatchedOp)
						}
					} else {
						if unpatchedOp == nil || unpatchedOp == patchedOp || unpatchedOp.Unknown || unpatchedVal.Unknown || unpatchedOp.ConfiguredReturn || unpatchedOp.Target != baseOps[uIdx].Target {
							t.Fatalf("unpatched side diverged from baseline: got=%+v base=%+v patched=%+v", unpatchedOp, baseOps[uIdx], patchedOp)
						}
						if slices.Contains(replacement.Answered, unpatchedOp) || slices.Contains(replacement.Possible, unpatchedOp) {
							t.Errorf("unpatched side linked to replacement: %+v", replacement)
						}
					}
					if len(replacement.Possible) != 0 {
						t.Errorf("unexpected possible replacement links: %+v", replacement.Possible)
					}
					if slices.ContainsFunc(unpatchedVal.Deps, func(d *graph.Value) bool { return d != nil && d.Raw == "7" }) {
						t.Errorf("unpatched checked value inherited configured dependency 7: %+v", unpatchedVal.Deps)
					}
				})
			}
		}
	}
}
