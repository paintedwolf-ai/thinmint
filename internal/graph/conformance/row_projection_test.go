package conformance_test

import (
	"slices"
	"strings"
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
				hasDeclGap := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
					return u.Extent == graph.DeclarationExtent
				})
				if !hasDeclGap {
					t.Errorf("expected DeclarationExtent unknown at lowering boundary, got unknowns=%+v", g.Unknowns)
				}
			})
		}
	}
}

func TestMixedWidthRowMissingParameterIsolation(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			lowerAll := func(body string) (string, []*graph.Test) {
				t.Helper()
				src := "import { test, expect } from 'vitest';\n" + body + "\n"
				r, err := readCore(map[string]string{
					"mixed.test." + ext: src,
				})
				if err != nil {
					t.Fatal(err)
				}
				return src, r.all()
			}
			assertShortMatches := func(label, src string, got, want *graph.Test) {
				t.Helper()
				if len(got.Unknowns) != len(want.Unknowns) || len(got.Unknowns) != 1 {
					t.Fatalf("%s: unknowns=%d, want %d (isolated)", label, len(got.Unknowns), len(want.Unknowns))
				}
				wantStart := strings.Index(src, ", ctx)") + 2
				wantEnd := wantStart + len("ctx")
				u := got.Unknowns[0]
				if u.Extent != graph.DeclarationExtent || u.Site.Line != 2 || u.Site.Start != wantStart || u.Site.End != wantEnd {
					t.Errorf("%s: unknown = (%v, %+v), want (declaration, line=2 [%d:%d])",
						label, u.Extent, u.Site, wantStart, wantEnd)
				}
				if len(got.Paths) != len(want.Paths) {
					t.Errorf("%s: paths=%d, want %d", label, len(got.Paths), len(want.Paths))
				}
			}
			assertFullClean := func(label string, got, want *graph.Test) {
				t.Helper()
				if len(got.Unknowns) != 0 || len(want.Unknowns) != 0 {
					t.Errorf("%s: full sibling inherited unknowns: got=%+v want=%+v", label, got.Unknowns, want.Unknowns)
				}
				if len(got.Paths) != len(want.Paths) || len(got.Parameters) != 2 {
					t.Errorf("%s: paths=%d (want %d), params=%d (want 2)", label, len(got.Paths), len(want.Paths), len(got.Parameters))
				}
			}

			// Used required second parameter: short rows match isolated short; full siblings stay clean.
			usedShortSrc, usedShortAll := lowerAll("test.each([[1]])('runs', (item, ctx) => { if (ctx) expect(item).toEqual(ctx) })")
			usedShort := usedShortAll[0]
			assertShortMatches("used/isolated_short", usedShortSrc, usedShort, usedShort)
			_, usedFullAll := lowerAll("test.each([[2, false]])('runs', (item, ctx) => { if (ctx) expect(item).toEqual(ctx) })")
			usedFull := usedFullAll[0]
			for _, tc := range []struct {
				name  string
				rows  string
				short []int
				full  []int
			}{
				{"short_then_full", "[[1], [2, false]]", []int{0}, []int{1}},
				{"reversed_full_then_short", "[[2, false], [1]]", []int{1}, []int{0}},
				{"multiple_short_rows", "[[1], [2, false], [3]]", []int{0, 2}, []int{1}},
			} {
				src, all := lowerAll("test.each(" + tc.rows + ")('runs', (item, ctx) => { if (ctx) expect(item).toEqual(ctx) })")
				for _, idx := range tc.short {
					assertShortMatches("used/"+tc.name, src, all[idx], usedShort)
					if all[idx].Checks[0].Operands[1].TruthByConstruction() {
						t.Errorf("used/%s row %d: omitted JS argument must not become runner-constructed truth", tc.name, idx)
					}
				}
				for _, idx := range tc.full {
					assertFullClean("used/"+tc.name, all[idx], usedFull)
				}
			}

			// Unused required second parameter: isolates declaration gap from use-site unknowns.
			unusedShortSrc, unusedShortAll := lowerAll("test.each([[1]])('runs', (item, ctx) => { expect(item).toEqual(1) })")
			unusedShort := unusedShortAll[0]
			assertShortMatches("unused/isolated_short", unusedShortSrc, unusedShort, unusedShort)
			_, unusedFullAll := lowerAll("test.each([[2, false]])('runs', (item, ctx) => { expect(item).toEqual(1) })")
			unusedFull := unusedFullAll[0]
			for _, tc := range []struct {
				name        string
				rows        string
				short, full int
			}{
				{"short_then_full", "[[1], [2, false]]", 0, 1},
				{"reversed", "[[2, false], [1]]", 1, 0},
			} {
				src, all := lowerAll("test.each(" + tc.rows + ")('runs', (item, ctx) => { expect(item).toEqual(1) })")
				assertShortMatches("unused/"+tc.name, src, all[tc.short], unusedShort)
				assertFullClean("unused/"+tc.name, all[tc.full], unusedFull)
			}

			// Defaulted second parameter: no unknowns on short or full rows.
			for _, rows := range []string{"[[1], [2, true]]", "[[2, true], [1]]"} {
				_, all := lowerAll("test.each(" + rows + ")('runs', (item, ctx = false) => { if (ctx) expect(item).toEqual(ctx) })")
				for i, g := range all {
					if len(g.Unknowns) != 0 {
						t.Errorf("defaulted %s row %d: unexpected unknowns %+v", rows, i, g.Unknowns)
					}
				}
			}

			// Rest parameter: preserves unknown row declaration gap.
			_, variadic := lowerAll("test.each([[1], [2, false]])('runs', (item, ...rest) => { expect(item).toBeDefined() })")
			if len(variadic) != 1 || !slices.ContainsFunc(variadic[0].Unknowns, func(u *graph.Unknown) bool { return u.Extent == graph.DeclarationExtent }) {
				t.Errorf("variadic mixed: expected single lowered test with DeclarationExtent unknown, got %d tests", len(variadic))
			}

			// Contrast JS omitted argument (each) vs runner injection (for).
			_, forAll := lowerAll("test.for([[1], [2, false]])('runs', (item, ctx) => { if (ctx) expect(item).toEqual(ctx) })")
			if len(forAll) != 2 {
				t.Fatalf("for mixed: got %d tests, want 2", len(forAll))
			}
			for i, g := range forAll {
				if len(g.Unknowns) != 0 || len(g.Paths) != 1 || len(g.Paths[0].Checks) != 1 || !g.Checks[0].Operands[1].TruthByConstruction() {
					t.Errorf("for mixed row %d: expected runner-injected context without unknowns", i)
				}
			}
		})
	}
}

func TestForKnownRowTypedFirstParameter(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			t.Parallel()
			g := lowered(t, map[string]string{
				"typed_first.test." + ext: "import { test, expect, type TestContext } from 'vitest';\ntest.for([false])('runs', (item: TestContext, ctx) => { if (ctx) expect(item).toEqual(ctx) })\n",
			})
			if len(g.Unknowns) != 0 || len(g.Paths) != 1 || len(g.Paths[0].Checks) != 1 || !g.Paths[0].IsSuccessful() {
				t.Fatalf("for([false]) typed first: unknowns=%d paths=%d", len(g.Unknowns), len(g.Paths))
			}
			if len(g.Parameters) != 1 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 2 {
				t.Fatalf("for([false]) typed first: params=%d checks=%d", len(g.Parameters), len(g.Checks))
			}
			first, second := g.Checks[0].Operands[0], g.Checks[0].Operands[1]
			if first != g.Parameters[0].Value || first.Raw != "false" {
				t.Errorf("first operand = (%+v), want parameter[0] false", first)
			}
			if second == g.Parameters[0].Value || !second.TruthByConstruction() {
				t.Errorf("second operand must be runner-injected context distinct from row parameter")
			}
		})
	}
}
