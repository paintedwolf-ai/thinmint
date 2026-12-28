package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestHookInputs(t *testing.T) {
	for _, lang := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, prefix, hook string
			open               bool
		}{
			{"ambient", "", "beforeAll(() => { state = 7; expect(state).toBe(7) })", false},
			{"per test", "", "beforeEach(() => { state = 7; expect(state).toBe(7) })", false},
			{"jest", "import { beforeAll, expect, test } from '@jest/globals'", "beforeAll(() => { state = 7; expect(state).toBe(7) })", false},
			{"imported", "import { beforeAll, expect, test } from 'vitest'", "beforeAll(() => { state = 7; expect(state).toBe(7) })", false},
			{"own arguments", "", "beforeAll(function () { state = arguments.length })", true},
			{"parameter", "", "beforeAll(ctx => { state = ctx })", true},
			{"rest", "", "beforeAll((...args) => { state = args.length })", true},
			{"default", "", "beforeAll((ctx = 7) => { state = ctx })", true},
			{"conditional", "", "if (enabled) beforeAll(() => { state = 7 })", true},
			{"cleanup order", "", "afterAll(() => { state = 7 }); afterAll(() => { expect(state).toBe(7) })", true},
			{"async", "", "beforeAll(async () => { state = 7 })", true},
		} {
			t.Run(lang+"/"+tc.name, func(t *testing.T) {
				src := tc.prefix + "\nlet state = 0;\n" + tc.hook + "\ntest('observe', () => { expect(state).toBe(7) })"
				g := branchTest(t, lang, "a.test."+lang, src)
				if g.Incomplete() != tc.open || len(g.Paths) != 1 {
					t.Fatalf("paths %d, gaps %v", len(g.Paths), g.Reasons)
				}
				checks := g.Paths[0].Checks
				if tc.open {
					if len(checks) != 1 || checks[0].Line != 4 {
						t.Fatal("ambiguous hook supplied a check or hid the test check")
					}
					return
				}
				if len(checks) != 2 || checks[0].Line != 3 || checks[1].Line != 4 {
					t.Fatalf("expected setup and test checks on the live path, got %v", checks)
				}
				if !slices.ContainsFunc(checks[1].Operands, func(v *graph.Value) bool {
					return v.Line == 3 && v.Raw == "7"
				}) {
					t.Error("test check lost the write from setup")
				}
			})
		}
	}
}

func TestGeneratorProviderHandoff(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		open       bool
	}{
		{"direct", "yield 7", false},
		{"nested declaration", "def inner(): yield from [2]\n    yield 7", false},
		{"iterable", "yield from [7]", true},
		{"generator", "yield from inner()", true},
		{"before plain", "yield from values\n    yield 7", true},
		{"after plain", "yield 7\n    yield from values", true},
		{"nested expression", "yield ((yield from values) or 7)", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `import pytest
def inner():
    yield 7
    assert True
@pytest.fixture
def item():
    values = []
    ` + tc.body + `
    assert True
def test_item(item):
    assert item == 7
`
			g := branchTest(t, "py", "test_item.py", src)
			if g.Incomplete() != tc.open || len(g.Checks) == 0 || len(g.Checks[0].Operands) == 0 {
				t.Fatalf("checks=%d, gaps=%v", len(g.Checks), g.Reasons)
			}
			value := g.Checks[0].Operands[0]
			if tc.open {
				if len(g.Checks) != 1 || !value.Unknown || !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
					return u.Extent == graph.DeclarationExtent && u.MayCheck && u.MayExit
				}) {
					t.Fatalf("expected one consumer with an unknown input and possible checks and exits, got %d checks, %+v, %v", len(g.Checks), value, g.Unknowns)
				}
			} else if value.Unknown || value.Raw != "7" || len(g.Checks) != 2 || g.Checks[1].Line >= g.Checks[0].Line {
				t.Fatalf("expected the supplied value followed by cleanup, got %+v, %d checks", value, len(g.Checks))
			}
		})
	}
}

func TestDelegatedFixtureMutations(t *testing.T) {
	for _, tc := range []struct {
		body string
		open bool
	}{
		{"yield box", false},
		{"yield from work(box)", true},
	} {
		src := `import pytest
@pytest.fixture
def box():
    global ready
    saved = [True]
    yield saved
    if saved[0]: assert saved
    assert ready
def work(box):
    global ready
    box[0] = False
    yield box
    ready = False
@pytest.fixture(autouse=True)
def prepare(box):
    ` + tc.body + `
def test_box(box):
    global ready
    ready = True
    if box[0]: assert box
`
		g := branchTest(t, "py", "test_state.py", src)
		if len(g.Checks) != 3 || g.Checks[0].Line != 20 || g.Checks[1].Line != 7 || g.Checks[2].Line != 8 {
			t.Fatalf("%s: expected test and outer cleanup, got %v", tc.body, g.Checks)
		}
		for _, c := range g.Checks[:2] {
			checked, skipped := false, false
			for _, path := range g.Paths {
				checked = checked || slices.Contains(path.Checks, c)
				skipped = skipped || !slices.Contains(path.Checks, c)
			}
			if !checked || skipped != tc.open {
				t.Errorf("%s: line %d checked=%v, skipped=%v", tc.body, c.Line, checked, skipped)
			}
		}
		if v := g.Checks[2].Operands[0]; v.Unknown != tc.open || !tc.open && v.Raw != "true" {
			t.Errorf("%s: state at cleanup = %+v", tc.body, v)
		}
	}
}

func TestExplicitYieldHook(t *testing.T) {
	for _, lang := range []string{"py", "js", "ts", "tsx"} {
		for _, form := range []string{"one", "each"} {
			give := st.N(syntax.Yield, st.A(syntax.AttrForm, form), st.P(syntax.PartValue, st.Name("items")))
			tree := st.File(t, st.Surface(t, lang), "test", st.Func("wrap", give, on("check", "after")), st.Func("run", on("check", "body")))
			items := tree.Root().All(syntax.PartItems)
			body := items[0].One(syntax.PartBody)
			hooks := []lifecycle.Hook{{Body: body, Around: body.One(syntax.PartItems)}}
			test := &lifecycle.Test{Declaration: items[1], Body: items[1].One(syntax.PartBody), Before: hooks, After: hooks, Runs: lifecycle.Verdict{Runs: true}}
			w := walkRow(&fileWalk{Lowerer: with(written{tree.Root()})}, test, nil, 0, maxWork, nil)
			want := []graph.Span{spanOf(test.Body.One(syntax.PartItems))}
			if form == "one" {
				want = append(want, spanOf(body.All(syntax.PartItems)[1]))
			}
			if w.test.Incomplete() != (form == "each") || !slices.EqualFunc(w.test.Checks, want, func(c *graph.Check, at graph.Span) bool { return c.Span == at }) {
				t.Errorf("%s %s: paths %v, gaps %v", lang, form, shown(w), w.test.Reasons)
			}
		}
	}
}
