package lower

import (
	"slices"
	"testing"
)

func TestCompoundTargetEvaluation(t *testing.T) {
	for _, tc := range []struct {
		surface, path, src string
	}{
		{"go", "a_test.go", "package a\nimport \"testing\"\nfunc TestA(t *testing.T) { items()[key()] += change() }"},
		{"py", "test_a.py", "def test_update():\n    items()[key()] += change()\n"},
		{"js", "a.test.js", "import {it} from 'vitest'; it('update', () => { items()[key()] += change() })"},
		{"ts", "a.test.ts", "import {it} from 'vitest'; it('update', () => { items().count += change() })"},
	} {
		t.Run(tc.surface, func(t *testing.T) {
			g := branchTest(t, tc.surface, tc.path, tc.src)
			var got []string
			for _, op := range g.Operations {
				got = append(got, op.Name)
			}
			want := []string{"items", "key", "change"}
			if tc.surface == "ts" {
				want = []string{"items", "change"}
			}
			if !slices.Equal(got, want) {
				t.Errorf("calls %v, want %v", got, want)
			}
		})
	}
}

func TestCompoundTargetSurvivesRebinding(t *testing.T) {
	for _, tc := range []struct{ update, initial, other string }{
		{"items[key] += (key = 1)", "items[0]", "items[1]"},
		{"box.count += (box = second).count", "first.count", "second.count"},
	} {
		t.Run(tc.update, func(t *testing.T) {
			g := branchTest(t, "js", "unit.test.js", `import {it, expect} from 'vitest'
it('update', () => {
  const first = {count: 1}, second = {count: 2}, items = [1, 2]
  let key = 0, box = first
  const updated = (`+tc.update+`)
  expect(updated).toBe(`+tc.initial+`)
  expect(updated).not.toBe(`+tc.other+`)
})`)
			if len(g.Checks) != 2 {
				t.Fatalf("checks %d", len(g.Checks))
			}
			for i, c := range g.Checks {
				if len(c.Operands) != 2 {
					t.Fatalf("operands %d", len(c.Operands))
				}
				result, read := c.Operands[0], c.Operands[1]
				if same := read == result || slices.Contains(read.Deps, result); same != (i == 0) {
					t.Errorf("check %d reads updated value %t", i, same)
				}
			}
		})
	}
}

func TestTypeDependentCompoundOrder(t *testing.T) {
	for _, tc := range []struct {
		update            string
		open, check, jump bool
	}{
		{"v[k] += 2", false, false, false},
		{"v[k] += amount", false, false, false},
		{"k += { amount = 3; 1 }", false, false, false},
		{"v[k] += { k = 1; 7 }", true, false, false},
		{"k += { k = 0; 1 }", true, false, false},
		{"v[key()] += step()", true, true, false},
		{"v[k] += { return; 2 }", true, false, true},
		{"v[k] += { assert_eq!(k, 0); 1 }", true, true, false},
	} {
		t.Run(tc.update, func(t *testing.T) {
			g := branchTest(t, "rs", "src/lib.rs", `#[test]
fn update() {
    let mut v = [1i32, 2];
    let mut k = 0;
    let mut amount = 1;
    `+tc.update+`;
    assert_eq!(v[0], 1);
}`)
			for _, u := range g.Unknowns {
				if u.Site.Line == 6 {
					if !tc.open || !g.HasWrites || u.MayCheck != tc.check || !u.MayExit || u.Jumps != tc.jump {
						t.Errorf("writes %t, uncertain effect %+v", g.HasWrites, u)
					}
					return
				}
			}
			if tc.open {
				t.Error("settled a compound write without proving the operand order")
			}
		})
	}
}
