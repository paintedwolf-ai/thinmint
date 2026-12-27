package lower

import (
	"slices"
	"testing"
)

func TestCompoundTargetEvaluation(t *testing.T) {
	for _, tc := range []struct {
		surface, path, src string
		want               []string
	}{
		{"go", "a_test.go", "package a\nimport \"testing\"\nfunc TestA(t *testing.T) { items()[key()] += change() }", []string{"items", "key", "change"}},
		{"py", "test_a.py", "def test_update():\n    items()[key()] += change()\n", []string{"items", "key", "change"}},
		{"js", "a.test.js", "import {it} from 'vitest'; it('update', () => { items()[key()] += change() })", []string{"items", "key", "change"}},
		{"ts", "a.test.ts", "import {it} from 'vitest'; it('update', () => { items().count += change() })", []string{"items", "change"}},
		{"go", "a_test.go", `package a
import "testing"
func TestA(t *testing.T) { *selectItem() += amount() }`, []string{"selectItem", "amount"}},
		{"rs", "src/lib.rs", `#[test] fn update() { *select_item() += 2; }`, []string{"select_item"}},
	} {
		t.Run(tc.surface, func(t *testing.T) {
			g := branchTest(t, tc.surface, tc.path, tc.src)
			var got []string
			for _, op := range g.Operations {
				got = append(got, op.Name)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("calls %v, want %v", got, tc.want)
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
		{"*select_item() += step()", true, true, false},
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

func TestDereferenceDestination(t *testing.T) {
	for _, tc := range []struct {
		update, a, b string
		changed      int
	}{
		{"*next() += 5", "6", "10", 0},
		{"p := next(); *p += 5", "6", "10", 0},
		{"_ = next(); *next() += 5", "1", "15", 1},
	} {
		t.Run(tc.update, func(t *testing.T) {
			g := branchTest(t, "go", "update_test.go", `package a
import "testing"
func TestUpdate(t *testing.T) {
    a,b := 1,10
    alias := &a
    seen := false
    next := func() *int {
        if seen { return &b }
        seen = true
        return alias
    }
    `+tc.update+`
    if a != `+tc.a+` {t.Error(1)}
    if b != `+tc.b+` {t.Error(2)}
}`)
			if g.Incomplete() || len(g.Checks) != 2 {
				t.Fatalf("checks %d, gaps %v", len(g.Checks), g.Reasons)
			}
			for i, c := range g.Checks {
				if len(c.Operands) != 2 {
					t.Fatalf("operands %v", c.Operands)
				}
				value := c.Operands[0]
				want := []string{"1", "10"}[i]
				if i == tc.changed {
					if value.Kind != "expression" || len(value.Args) != 2 || value.Args[0].Raw != want || value.Args[1].Raw != "5" {
						t.Errorf("wrong update on target %d: %+v", i, value)
					}
				} else if value.Raw != want {
					t.Errorf("changed other target %d: %+v", i, value)
				}
			}
		})
	}
}
