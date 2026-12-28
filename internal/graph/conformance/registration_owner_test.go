package conformance_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func TestSubtestRegistrationOwnership(t *testing.T) {
	const register = `import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)
func verify(t *testing.T, want int) {
	t.Run("case", func(t *testing.T) {
		if total(1) != want { t.Error(want) }
	})
}
func both(t *testing.T) { verify(t, 3); verify(t, 5) }
func trial(t *testing.T) { if total(2) != 6 { t.Error() } }
`
	other := golang(`import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)
func TestCount(t *testing.T) { both(t); verify(t, 11) }
`)
	other["helper_test.go"] = "package shop\n" + register
	for _, tc := range []struct {
		name        string
		files       map[string]string
		names, want []string
	}{
		{"parents", golang(register + `
func TestCount(t *testing.T) {
	t.Run("a", func(t *testing.T) { verify(t, 7) })
	t.Run("b", func(t *testing.T) { verify(t, 9) })
}`), []string{"TestCount", "TestCount/a", "TestCount/a/case", "TestCount/b", "TestCount/b/case"}, []string{"", "", "7", "", "9"}},
		{"calls", golang(register + `
func TestCount(t *testing.T) {
	both(t)
	verify(t, 8)
}`), []string{"TestCount", "TestCount/case", "TestCount/case", "TestCount/case"}, []string{"", "3", "5", "8"}},
		{"separate file", other, []string{"TestCount", "TestCount/case", "TestCount/case", "TestCount/case"}, []string{"", "3", "5", "11"}},
		{"local", golang(register + `
func TestCount(t *testing.T) {
	check := func(want int) {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
	check(3)
	check(5)
}`), []string{"TestCount", "TestCount/case", "TestCount/case"}, []string{"", "3", "5"}},
		{"captured by children", golang(register + `
func TestCount(t *testing.T) {
	check := func(t *testing.T, want int) {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
	t.Run("low", func(t *testing.T) { check(t, 3) })
	t.Run("high", func(t *testing.T) { check(t, 5) })
}`), []string{"TestCount", "TestCount/low/case", "TestCount/high/case", "TestCount/low", "TestCount/high"}, []string{"", "3", "5", "", ""}},
		{"inline", golang(register + `
func TestCount(t *testing.T) {
	func(want int) {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}(4)
}`), []string{"TestCount", "TestCount/case"}, []string{"", "4"}},
		{"wrapped", golang(register + `
func wrap(t *testing.T, want int) {
	check := func() {
		t.Run("case", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
	check()
}
func TestCount(t *testing.T) { wrap(t, 3); wrap(t, 5) }
`), []string{"TestCount", "TestCount/case", "TestCount/case"}, []string{"", "3", "5"}},
		{"callback", golang(register + `
func TestCount(t *testing.T) { t.Run("low", trial); t.Run("high", trial) }
`), []string{"TestCount", "TestCount/low", "TestCount/high"}, []string{"", "6", "6"}},
		{"helper rows", golang(register + `
func rows(t *testing.T) {
	for _, want := range []int{4, 8} {
		t.Run("number", func(t *testing.T) { if total(1) != want { t.Error() } })
	}
}
func TestCount(t *testing.T) { rows(t); rows(t) }
`), []string{"TestCount", "TestCount/number[0]", "TestCount/number[1]", "TestCount/number[0]", "TestCount/number[1]"}, []string{"", "4", "8", "4", "8"}},
		{"parameter rows", python(`import pytest
@pytest.mark.parametrize("want", [7, 9])
def test_count(want):
    assert total(1) == want
`), []string{"test_count[0]", "test_count[1]"}, []string{"7", "9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := readCore(tc.files)
			if err != nil {
				t.Fatal(err)
			}
			got := r.all()
			if len(got) != len(tc.names) {
				t.Fatalf("got %d registered tests, want %d", len(got), len(tc.names))
			}
			for i, x := range got {
				if x.Name != tc.names[i] {
					t.Errorf("registration %d is %s, want %s", i, x.Name, tc.names[i])
				}
				if want := tc.want[i]; want == "" {
					if len(x.Checks) != 0 {
						t.Errorf("%s inherited %d child checks", x.Name, len(x.Checks))
					}
				} else if len(x.Checks) != 1 || len(x.Checks[0].Operands) != 2 || x.Checks[0].Operands[1].Raw != want {
					t.Errorf("registration %d (%s) needs one check against %s, got %d checks (%v)", i, x.Name, want, len(x.Checks), x.Reasons)
				}
			}
		})
	}
}

func TestCallbackRegistration(t *testing.T) {
	for _, tc := range []struct {
		name, run       string
		activated, open bool
	}{
		{"unused", "_ = check", false, false},
		{"escaped", "submit(check)", false, true},
		{"conditional", "if testing.Short() { check() }", true, false},
		{"both", "submit(check); check()", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := readCore(golang(`import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)
var submit func(func())
func TestAmount(t *testing.T) {
	check := func() {
		t.Run("rate", func(t *testing.T) { if rate() != 2 { t.Error() } })
	}
	` + tc.run + `
}
func rate() int { return 2 }
`))
			if err != nil {
				t.Fatal(err)
			}
			tests := r.all()
			if len(tests) == 0 || tests[0].Name != "TestAmount" || len(tests[0].Checks) != 0 {
				t.Fatalf("parent and children: %v", tests)
			}
			if tc.activated {
				if len(tests) != 2 || tests[1].Name != "TestAmount/rate" || len(tests[1].Checks) != 1 {
					t.Fatalf("active tests: %v", tests)
				}
			} else if len(tests) != 1 {
				t.Fatalf("unexpected child: %v", tests)
			}
			parent := tests[0]
			if len(parent.Paths) == 0 {
				t.Fatal("missing parent path")
			}
			for _, path := range parent.Paths {
				empty, known := parent.ChecksNothingOn(path)
				if known == tc.open || known && !empty {
					t.Errorf("checks nothing on parent path: empty=%v, known=%v, want open=%v", empty, known, tc.open)
				}
			}
		})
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

func TestBoundCleanup(t *testing.T) {
	for _, tc := range []struct {
		body string
		runs int
	}{
		{"t.Cleanup(done); sink.Use(t); t.Cleanup(done)", 2},
		{"t.Cleanup(done); sink.Use(t); f := t.Cleanup; f(done)", 2},
		{"defer t.Cleanup(done); t = nil", 1},
		{"t = nil; defer t.Cleanup(done)", 0},
		{"f := t.Cleanup; t = nil; f(done)", 1},
		{"t = sink.Handle(); t.Cleanup(done)", 0},
		{"other := &item{}; sink.Use(other); other.Cleanup(done)", 0},
	} {
		t.Run(tc.body, func(t *testing.T) {
			g := lowered(t, golang(`import ("testing"; "example.net/sink")
type item struct { Cleanup func(func()) }
func TestClose(t *testing.T) {
	done := func(){ sink.Close() }
	`+tc.body+`
}`))
			var registered, runs int
			for _, r := range g.Regions {
				for _, op := range r.Operations {
					if op.Total && (op.Name == "t.Cleanup" || op.Name == "other.Cleanup" || op.Name == "f") {
						registered++
					}
					if op.Name == "sink.Close" {
						for parent := r; parent != nil; parent = parent.Parent {
							if parent.Kind == "cleanup" {
								runs++
								break
							}
						}
					}
				}
			}
			if registered != tc.runs || runs != tc.runs {
				t.Fatalf("registered %d, cleanup ran %d times, want %d", registered, runs, tc.runs)
			}
		})
	}
}
