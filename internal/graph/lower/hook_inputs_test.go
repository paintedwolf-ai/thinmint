package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
		{"nested expression", "yield (yield from inner())", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `import pytest
def inner():
    yield 7
    assert False
@pytest.fixture
def item():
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
