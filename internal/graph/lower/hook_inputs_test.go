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
