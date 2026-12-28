package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestRowProjectionEvidence(t *testing.T) {
	p := *pairPlan(t)
	for _, tc := range []struct{ name, body, want string }{
		{"value", `if row.value!="ok"{ t.Fatal() }`, "clear"},
		{"sibling", `if row.label==""{ t.Fatal() }`, "unknown"},
		{"size only", `if len(row.value)!=2{ t.Fatal() }`, "unknown"},
		{"first only", `if row.value!="ok"{ t.Fatal() };break`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"prod.go": `package p
func compute(x int) string { return "ok" }`,
				"a_test.go": `package p
import "testing"
type Row struct { value, label string }
func TestResult(t *testing.T) {
	got:=compute(1)
	if len(got)!=2{ t.Fatal() }
	for _,row:=range []Row{{value:"ok",label:"A"},{value:got,label:"B"}}{
		` + tc.body + `
	}
}`,
			}
			got, detail, _ := answer(p, pair{Surface: "go", Rule: "T703"}, &pairCase{Expect: tc.want, files: files})
			if got != tc.want {
				t.Fatalf("expected %s, got %s (%s)", tc.want, got, detail)
			}
		})
	}
}

func TestArrayTableSecondPositionalOperandLowering(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			r, err := readCore(map[string]string{
				"prod." + ext: "export function compute(n) { return n + 1 }",
				"pair.test." + ext: `import {test, expect} from 'vitest'
import {compute} from './prod'
test.each([[1, 2], [1, 9]])('pair', (x, y) => {
  expect(compute(x)).toBe(y)
})
`,
			})
			if err != nil {
				t.Fatal(err)
			}
			all := r.all()
			if len(all) != 2 {
				t.Fatalf("got %d lowered tests, want 2", len(all))
			}
			if all[0].Name == all[1].Name {
				t.Errorf("second-column-only change collided row identities: %q == %q", all[0].Name, all[1].Name)
			}
			want := [][2]string{{"1", "2"}, {"1", "9"}}
			for i, g := range all {
				if g.Failed() || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
					t.Fatalf("row %d: failed=%t checks=%d", i, g.Failed(), len(g.Checks))
				}
				if slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool { return u.Extent == graph.DeclarationExtent }) {
					t.Errorf("row %d: valid table unexpectedly recorded DeclarationExtent unknown: %+v", i, g.Unknowns)
				}
				first := g.Checks[0].Operands[0]
				second := g.Checks[0].Operands[1]
				if first.Origin == nil || first.Origin.Name != "compute" || len(first.Origin.Arguments) != 1 || first.Origin.Arguments[0].Raw != want[i][0] {
					t.Errorf("row %d: first positional arg = %+v, want compute(%s)", i, first.Origin, want[i][0])
				}
				if second.Unknown || second.Raw != want[i][1] {
					t.Errorf("row %d: second positional operand = (kind=%q raw=%q unknown=%t), want %s", i, second.Kind, second.Raw, second.Unknown, want[i][1])
				}
			}
		})
	}
}

func TestArrayTableDeclarationGapExtentAtLowering(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, body string
		}{
			{"unknown-row", "test.each([[2], make()])('hidden', x => { expect(x).toBeGreaterThan(0) })"},
			{"variadic-param", "test.each([1])('rest', (...x) => { expect(x).toBeDefined() })"},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				g := lowered(t, map[string]string{
					"gap.test." + ext: "import {test, expect} from 'vitest'\nimport {make} from 'settings'\n" + tc.body + "\n",
				})
				if g.Failed() {
					t.Fatalf("unexpected lowering failure")
				}
				if len(g.Checks) != 1 {
					t.Fatalf("expected 1 retained body check, got %d", len(g.Checks))
				}
				hasDeclGap := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
					return u.Extent == graph.DeclarationExtent && !u.MayExit && !u.Jumps
				})
				if !hasDeclGap {
					t.Errorf("expected non-exiting DeclarationExtent unknown at lowering boundary, got unknowns=%+v", g.Unknowns)
				}
				on, known := g.OnModeledPath(g.Checks[0])
				if !on || !known {
					t.Errorf("row-only declaration uncertainty must preserve OnModeledPath for retained check: on=%v known=%v unknowns=%+v", on, known, g.Unknowns)
				}
			})
		}

		// Control: an actual non-row declaration gap (external beforeEach hook)
		// marks DeclarationExtent with MayExit=true and disables OnModeledPath.
		t.Run(ext+"/body-control-loss-control", func(t *testing.T) {
			t.Parallel()
			g := lowered(t, map[string]string{
				"loss.test." + ext: "import {test, expect, beforeEach} from 'vitest'\nimport {make} from 'settings'\nbeforeEach(make)\ntest('loss', () => {\n  expect(1).toBe(1)\n})\n",
			})
			if len(g.Checks) != 1 {
				t.Fatalf("expected 1 retained check alongside external hook gap, got %d (unknowns=%+v)", len(g.Checks), g.Unknowns)
			}
			hasControlLoss := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				return u.Extent == graph.DeclarationExtent && (u.MayExit || u.Jumps)
			})
			if !hasControlLoss {
				t.Errorf("expected exiting/jumping DeclarationExtent unknown for external hook gap, got unknowns=%+v", g.Unknowns)
			}
			on, known := g.OnModeledPath(g.Checks[0])
			if on || known {
				t.Errorf("non-row declaration control loss must disable OnModeledPath: on=%v known=%v unknowns=%+v", on, known, g.Unknowns)
			}
		})
	}
}
