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

func TestRowCallbackArguments(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, typed := range []bool{false, true} {
			if typed && ext == "js" {
				continue
			}
			name, param, imports := ext, "ctx", ""
			if typed {
				name += "/typed"
				param += ": TestContext"
				imports = ", type TestContext"
			}
			t.Run(name, func(t *testing.T) {
				observe := func(registration string) *graph.Test {
					return lowered(t, map[string]string{"rates.test." + ext: "import { test, expect" + imports + " } from 'vitest';\ntest." + registration + "('runs', (item, " + param + ") => { if(ctx) expect(item).toEqual(ctx) })"})
				}
				actual := func(g *graph.Test) *graph.Value {
					t.Helper()
					if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
						t.Fatal("missing comparison")
					}
					return g.Checks[0].Operands[1]
				}
				for _, rows := range []string{"[[1]]", "[{rate:1}]"} {
					missing := observe("each(" + rows + ")")
					if len(missing.Unknowns) != 1 || missing.Unknowns[0].Site.Line != 2 || len(missing.Paths) != 2 {
						t.Fatalf("each(%s) supplied a context or lost the missing input", rows)
					}
					if len(missing.Paths[0].Checks)+len(missing.Paths[1].Checks) != 1 || actual(missing).AlwaysTruthy() {
						t.Errorf("each(%s) should leave check reachability open", rows)
					}
					whole := observe("for(" + rows + ")")
					if !actual(whole).TruthByConstruction() || len(whole.Unknowns) != 0 || len(whole.Paths) != 1 || len(whole.Paths[0].Checks) != 1 || !whole.Paths[0].IsSuccessful() {
						t.Errorf("for(%s) lost the context after the row", rows)
					}
				}
				unread := observe("for(externalRows)")
				if !actual(unread).TruthByConstruction() || len(unread.Unknowns) == 0 || len(unread.Paths) != 1 || len(unread.Paths[0].Checks) != 1 {
					t.Error("an unread whole row still precedes the context")
				}
				for _, method := range []string{"for", "each"} {
					src := "import { test, expect" + imports + " } from 'vitest';\ntest." + method + "(externalRows)('runs', (" + param + ") => { if (!ctx) expect(1).toEqual(ctx) })"
					row := lowered(t, map[string]string{"rates.test." + ext: src})
					if actual(row).AlwaysTruthy() || len(row.Unknowns) == 0 || len(row.Paths) != 2 || len(row.Paths[0].Checks)+len(row.Paths[1].Checks) != 1 {
						t.Errorf("%s: the runner cannot supply the unread row", method)
					}
				}
				g := observe("each([[1, false]])")
				if len(g.Parameters) != 2 || actual(g) != g.Parameters[1].Value || actual(g).Raw != "false" || len(g.Paths) != 1 || len(g.Paths[0].Checks) != 0 {
					t.Error("the second operand must be the supplied false cell")
				}
			})
		}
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

func TestHeldRowArguments(t *testing.T) {
	plan := *pairPlan(t)
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			for _, method := range []string{"each", "for"} {
				for _, head := range []string{"test." + method + "([0,1])", "const run = test." + method + "([0,1]); run"} {
					src := "import {test,expect} from 'vitest'; " + head + "('present', n => { expect(n).toBeTruthy() })"
					files := map[string]string{"rates.test." + ext: src}
					got, detail, r := answer(plan, pair{Surface: ext, Rule: "T405"}, &pairCase{Expect: "clear", files: files})
					if got != "clear" || len(r.all()) != 2 {
						t.Fatalf("%s: expected two rows without a finding, got %s (%s)", head, got, detail)
					}
					for i, g := range r.all() {
						if len(g.Parameters) != 1 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 1 {
							t.Fatalf("%s: missing checked row %d", head, i)
						}
						cell := g.Parameters[0].Value
						if cell != g.Checks[0].Operands[0] || cell.Unknown || cell.Kind != "number" || cell.Raw != []string{"0", "1"}[i] {
							t.Errorf("%s: wrong input to check %d: %+v", head, i, cell)
						}
						target := "rates.test." + ext + "::" + g.Name
						rowGot, rowDetail, _ := answer(plan, pair{Surface: ext, Rule: "T405"}, &pairCase{Target: target, Expect: "clear", files: files})
						if rowGot != "clear" {
							t.Errorf("%s row %s: expected clear as sole target, got %s (%s)", head, g.Name, rowGot, rowDetail)
						}
					}
					// Paired positive control: constant-true check in held callback matches on each row individually.
					posSrc := "import {test,expect} from 'vitest'; " + head + "('present', n => { expect(true).toBeTruthy() })"
					posFiles := map[string]string{"rates.test." + ext: posSrc}
					for _, name := range []string{"present[0]", "present[1]"} {
						target := "rates.test." + ext + "::" + name
						posGot, posDetail, _ := answer(plan, pair{Surface: ext, Rule: "T405"}, &pairCase{Target: target, Expect: "match", files: posFiles})
						if posGot != "match" {
							t.Errorf("%s positive %s: expected match, got %s (%s)", head, name, posGot, posDetail)
						}
					}
				}
			}
		})
	}
}

func TestHeldLostFocusSiblingMaySkip(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			for _, tc := range []struct {
				name        string
				body        string
				wantTests   int
				wantSkipped bool
				wantMaySkip bool
			}{
				{
					name:        "intact_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); run.only('a', () => { expect(2).toBe(2) })",
					wantTests:   2,
					wantSkipped: true,
					wantMaySkip: false,
				},
				{
					name:        "handoff_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); run.only('a', () => { expect(2).toBe(2) })",
					wantTests:   1,
					wantSkipped: false,
					wantMaySkip: true,
				},
				{
					name:        "handoff_plain",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); run('a', () => { expect(2).toBe(2) })",
					wantTests:   2,
					wantSkipped: false,
					wantMaySkip: false,
				},
				{
					name:        "unrelated_local_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const local = makeObj(); local.only('a', () => { expect(2).toBe(2) })",
					wantTests:   1,
					wantSkipped: false,
					wantMaySkip: false,
				},
				{
					name:        "unreachable_handoff_only",
					body:        "test('first', () => { expect(1).toBe(1) }); const run = test.extend({}); handOff(run); if (false) { run.only('a', () => { expect(2).toBe(2) }) }",
					wantTests:   1,
					wantSkipped: false,
					wantMaySkip: false,
				},
			} {
				r, err := readCore(map[string]string{
					"focus.test." + ext: "import { test, expect } from 'vitest'; " + tc.body,
				})
				if err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				all := r.all()
				if len(all) != tc.wantTests {
					t.Fatalf("%s: got %d tests, want %d", tc.name, len(all), tc.wantTests)
				}
				first := all[0]
				if first.Name != "first" || first.Skipped != tc.wantSkipped || first.MaySkip != tc.wantMaySkip {
					t.Errorf("%s: first=(name=%q skipped=%t maySkip=%t), want (first, skipped=%t, maySkip=%t)",
						tc.name, first.Name, first.Skipped, first.MaySkip, tc.wantSkipped, tc.wantMaySkip)
				}
			}
		})
	}
}
