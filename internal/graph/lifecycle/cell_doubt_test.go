package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

// TestTableRowCellDoubt verifies the split between table-spine stability and
// per-cell mutation doubt across JS/TS, Python, and Go.
//
// Rust is intentionally omitted for table-registration controls because
// thinmint's built-in frameworks define no Rust parameterized row runner
// (only single #[test] functions); Rust's value.copies is [record, collection].
func TestTableRowCellDoubt(t *testing.T) {
	t.Parallel()

	t.Run("js", func(t *testing.T) {
		t.Parallel()
		const imp = "import {test} from 'vitest'\n"

		// 1. Scalar cells: rows known, no cell doubted.
		rows := checkTable(t, "scalars", map[string]string{
			"a.test.ts": imp + "const cases = [[1, 'a'], [2, 'b']]\ntest.each(cases)('s', (n, s) => {})\n",
		}, "a.test.ts", 2)
		assertNoDoubt(t, "scalars", rows)

		// 2. One passed reference cell: rows known, ref cell doubted, sibling scalar clean.
		rows = checkTable(t, "one passed ref", map[string]string{
			"a.test.ts": imp + "const cases = [['ok', {v: 1}], ['two', {v: 2}]]\nmutate(cases[0][1])\ntest.each(cases)('s', (name, obj) => {})\n",
		}, "a.test.ts", 2)
		assertCellDoubt(t, "one passed ref row0 name", rows[0].Cells[0], false)
		assertCellDoubt(t, "one passed ref row0 obj", rows[0].Cells[1], true)
		assertCellDoubt(t, "one passed ref row1 name", rows[1].Cells[0], false)
		assertCellDoubt(t, "one passed ref row1 obj", rows[1].Cells[1], false)

		// 3. Row itself passed: JS shares row object so all cells of row 0 are doubted.
		rows = checkTable(t, "row passed", map[string]string{
			"a.test.ts": imp + "const cases = [['ok', 1], ['two', 2]]\nmutate(cases[0])\ntest.each(cases)('s', (name, n) => {})\n",
		}, "a.test.ts", 2)
		assertCellDoubt(t, "row passed row0 name", rows[0].Cells[0], true)
		assertCellDoubt(t, "row passed row0 n", rows[0].Cells[1], true)
		assertCellDoubt(t, "row passed row1 name", rows[1].Cells[0], false)
		if rows[0].Cells[0].Doubt[0].Part.Valid() {
			t.Errorf("js row passed: expected whole-cell doubt (invalid Part), got %v", rows[0].Cells[0].Doubt[0].Part)
		}

		// 4. List passed: must stay unknown.
		checkTable(t, "list passed", map[string]string{
			"a.test.ts": imp + "const cases = [[1], [2]]\nmutate(cases)\ntest.each(cases)('s', (x) => {})\n",
		}, "a.test.ts", 0)

		// 5. Cell pointing back into the list: must stay unknown.
		checkTable(t, "back-pointer", map[string]string{
			"a.test.ts": imp + "const cases = [{v: 1}]\ncases[0].self = cases\ntest.for(cases)('s', (tc) => {})\n",
		}, "a.test.ts", 0)

		// 6. Shared named object across two rows awaits collection-entry tracking PR.
		checkTable(t, "shared cell", map[string]string{
			"a.test.ts": imp + "const shared = {v: 1}\nconst cases = [['a', shared], ['b', shared]]\nmutate(cases[0][1])\ntest.each(cases)('s', (name, obj) => {})\n",
		}, "a.test.ts", 0)

		// 7. Module-level table with passed cell: doubt kept at row start.
		rows = checkTable(t, "module table", map[string]string{
			"a.test.ts": imp + "const cases = [{name: 'a', obj: {v: 1}}]\nfor (const tc of cases) {\n  test(tc.name, () => { mutate(tc.obj) })\n}\n",
		}, "a.test.ts", 1)
		assertCellDoubt(t, "module table row0", rows[0].Cells[0], true)

		// 8. Writes to table: replace, push, sort all stay unknown.
		for name, write := range map[string]string{
			"replace": "cases[0] = [3]",
			"push":    "cases.push([3])",
			"sort":    "cases.sort()",
		} {
			checkTable(t, "write "+name, map[string]string{
				"a.test.ts": imp + "const cases = [[1], [2]]\n" + write + "\ntest.each(cases)('s', (x) => {})\n",
			}, "a.test.ts", 0)
		}

		// 9. mutate(tc) before test(tc.name, ...) keeps the row with doubt;
		// mutate(tc) inside a local loop body omits row-start doubt.
		rows = checkTable(t, "mutate before register", map[string]string{
			"a.test.ts": imp + "const cases = [{name: 'a', obj: {v: 1}}]\nfor (const tc of cases) {\n  mutate(tc)\n  test(tc.name, () => {})\n}\n",
		}, "a.test.ts", 1)
		assertCellDoubt(t, "mutate before register row0", rows[0].Cells[0], true)
		checkTable(t, "mutate inside body", map[string]string{
			"a.test.ts": imp + "const cases = [{name: 'a', obj: {v: 1}}]\nfor (const tc of cases) {\n  test(tc.name, () => { mutate(tc) })\n}\n",
		}, "a.test.ts", 1)

		// 10. Fresh local cell only touched in its own row body: no doubt at row start.
		tests, _, err := discoverIn(t, frameworks.Builtin(), "a.test.ts", map[string]string{
			"a.test.ts": imp + "test('wrap', () => {\n  const cases = [{name: 'a', obj: {v: 1}}]\n  for (const tc of cases) {\n    test(tc.name, () => {\n      const before = tc.obj.v\n      mutate(tc.obj)\n      const after = tc.obj.v\n    })\n  }\n})\n",
		})
		if err != nil {
			t.Fatalf("fresh local cell: err=%v", err)
		}
		var inner *Test
		for _, x := range tests {
			if x.Parent != nil {
				inner = x
				break
			}
		}
		if inner == nil || len(inner.Rows) != 1 {
			t.Fatalf("fresh local cell: expected 1 inner row, got %v", inner)
		}
		assertNoDoubt(t, "fresh local cell", inner.Rows)

		// 11. Body reaches another row via table name: must doubt at row start.
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const cases = [{name: 'a', obj: {v: 1}}, {name: 'b', obj: {v: 2}}]
  for (const tc of cases) {
    test(tc.name, () => {
      const before = tc.obj.v
      mutate(cases[1].obj)
    })
  }
})`)
		if len(inner.Rows) != 2 {
			t.Fatalf("js body names table: expected 2 rows, got %d", len(inner.Rows))
		}
		assertCellDoubt(t, "js body names table row1", inner.Rows[1].Cells[0], true)

		// 12. Nested loop runs same row more than once: must doubt at row start.
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const cases = [{name: 'a', obj: {v: 1}}]
  for (const mode of ['x', 'y']) {
    for (const tc of cases) {
      test(mode + tc.name, () => {
        const before = tc.obj.v
        mutate(tc.obj)
      })
    }
  }
})`)
		if len(inner.Rows) != 2 {
			t.Fatalf("js nested loop: expected 2 rows, got %d", len(inner.Rows))
		}
		assertCellDoubt(t, "js nested loop row0 mode", inner.Rows[0].Cells[0], false)
		assertCellDoubt(t, "js nested loop row0 tc", inner.Rows[0].Cells[1], true)
		assertCellDoubt(t, "js nested loop row1 tc", inner.Rows[1].Cells[1], true)

		// 13. Second local alias inside body of single local loop: stays precise (no row-start doubt).
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const cases = [{name: 'a', obj: {v: 1}}]
  for (const tc of cases) {
    test(tc.name, () => {
      const x = tc.obj
      mutate(x)
    })
  }
})`)
		if len(inner.Rows) != 1 {
			t.Fatalf("js alias inside body: expected 1 row, got %d", len(inner.Rows))
		}
		assertNoDoubt(t, "js alias inside body", inner.Rows)

		// 14. Alias of table inside body mutating another row: must keep row-start doubt.
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const cases = [{name: 'a', obj: {v: 1}}, {name: 'b', obj: {v: 2}}]
  for (const tc of cases) {
    test(tc.name, () => {
      const alias = cases
      mutate(alias[1].obj)
    })
  }
})`)
		if len(inner.Rows) != 2 {
			t.Fatalf("js table alias: expected 2 rows, got %d", len(inner.Rows))
		}
		assertCellDoubt(t, "js table alias row1", inner.Rows[1].Cells[0], true)

		// 15. Item stored in a name declared outside the loop body loses its loop route.
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const cases = [{name: 'a', obj: {v: 1}}, {name: 'b', obj: {v: 2}}]
  let last
  for (const tc of cases) {
    last = tc
    test(tc.name, () => {
      check(tc.obj)
      mutate(last.obj)
    })
  }
})`)
		if len(inner.Rows) != 2 {
			t.Fatalf("js item escapes loop: expected 2 rows, got %d", len(inner.Rows))
		}
		assertCellDoubt(t, "js item escapes loop row0", inner.Rows[0].Cells[0], true)
		assertCellDoubt(t, "js item escapes loop row1", inner.Rows[1].Cells[0], true)

		// 16. Item stored in a name declared inside the loop body stays precise.
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const cases = [{name: 'a', obj: {v: 1}}]
  for (const tc of cases) {
    const local = tc
    test(tc.name, () => {
      mutate(local.obj)
    })
  }
})`)
		if len(inner.Rows) != 1 {
			t.Fatalf("js item stays in loop: expected 1 row, got %d", len(inner.Rows))
		}
		assertNoDoubt(t, "js item stays in loop", inner.Rows)

		// 17. var inside a loop body has function scope, so it escapes the loop.
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const cases = [{name: 'a', obj: {v: 1}}, {name: 'b', obj: {v: 2}}]
  for (const tc of cases) {
    var last = tc
    test(tc.name, () => {
      mutate(last.obj)
    })
  }
})`)
		if len(inner.Rows) != 2 {
			t.Fatalf("js var escapes loop: expected 2 rows, got %d", len(inner.Rows))
		}
		assertCellDoubt(t, "js var escapes loop row0", inner.Rows[0].Cells[0], true)
		assertCellDoubt(t, "js var escapes loop row1", inner.Rows[1].Cells[0], true)

		// 18. Method call on a cell or row keeps the rows with doubt.
		rows = checkTable(t, "method on cell", map[string]string{
			"a.test.ts": imp + "const cases = [['a', {y: []}], ['b', {y: []}]]\ncases[0][1].y.push(1)\ntest.each(cases)('s', (name, obj) => {})\n",
		}, "a.test.ts", 2)
		assertCellDoubt(t, "method on cell row0 name", rows[0].Cells[0], false)
		assertCellDoubt(t, "method on cell row0 obj", rows[0].Cells[1], true)
		assertCellDoubt(t, "method on cell row1 obj", rows[1].Cells[1], false)

		rows = checkTable(t, "method on row", map[string]string{
			"a.test.ts": imp + "const cases = [['a', 1], ['b', 2]]\ncases[0].push(3)\ntest.each(cases)('s', (name, n) => {})\n",
		}, "a.test.ts", 2)
		assertCellDoubt(t, "method on row row0 name", rows[0].Cells[0], true)
		assertCellDoubt(t, "method on row row0 n", rows[0].Cells[1], true)
		if !rows[0].Cells[0].Doubt[0].Replaced {
			t.Errorf("method on row row0 name: expected Replaced doubt")
		}
		assertCellDoubt(t, "method on row row1 name", rows[1].Cells[0], false)

		// 19. Call result in a cell may alias the same object across rows.
		inner = findSubtest(t, "a.test.ts", imp+`test('wrap', () => {
  const base = {v: 1}
  const get = () => base
  const cases = [{name: 'a', in: get()}, {name: 'b', in: get()}]
  for (const tc of cases) {
    test(tc.name, () => {
      mutate(tc.in)
    })
  }
})`)
		if len(inner.Rows) != 2 {
			t.Fatalf("js get() cell: expected 2 rows, got %d", len(inner.Rows))
		}
		assertCellDoubt(t, "js get() cell row0", inner.Rows[0].Cells[0], true)
		assertCellDoubt(t, "js get() cell row1", inner.Rows[1].Cells[0], true)
	})

	t.Run("python", func(t *testing.T) {
		t.Parallel()
		const imp = "import pytest\n"

		// 1. Scalar cells.
		rows := checkTable(t, "scalars", map[string]string{
			"test_a.py": imp + "cases = [('ok', 1), ('two', 2)]\n@pytest.mark.parametrize('name,n', cases)\ndef test_s(name, n): pass\n",
		}, "test_a.py", 2)
		assertNoDoubt(t, "scalars", rows)

		// 2. One passed reference cell: ref cell doubted, sibling scalar clean.
		rows = checkTable(t, "one passed ref", map[string]string{
			"test_a.py": imp + "cases = [['ok', {'v': 1}], ['two', {'v': 2}]]\nmutate(cases[0][1])\n@pytest.mark.parametrize('name,obj', cases)\ndef test_s(name, obj): pass\n",
		}, "test_a.py", 2)
		assertCellDoubt(t, "py ref row0 name", rows[0].Cells[0], false)
		assertCellDoubt(t, "py ref row0 obj", rows[0].Cells[1], true)
		assertCellDoubt(t, "py ref row1 obj", rows[1].Cells[1], false)

		// 3. Row itself passed: Python shares list/dict so all cells doubted.
		rows = checkTable(t, "row passed", map[string]string{
			"test_a.py": imp + "cases = [['ok', 1], ['two', 2]]\nmutate(cases[0])\n@pytest.mark.parametrize('name,n', cases)\ndef test_s(name, n): pass\n",
		}, "test_a.py", 2)
		assertCellDoubt(t, "py row passed row0 name", rows[0].Cells[0], true)
		assertCellDoubt(t, "py row passed row0 n", rows[0].Cells[1], true)
		assertCellDoubt(t, "py row passed row1 name", rows[1].Cells[0], false)

		// 4. List passed: unknown.
		checkTable(t, "list passed", map[string]string{
			"test_a.py": imp + "cases = [(1,), (2,)]\nmutate(cases)\n@pytest.mark.parametrize('x', cases)\ndef test_s(x): pass\n",
		}, "test_a.py", 0)

		// 6. Shared named object across two rows awaits collection-entry tracking PR.
		checkTable(t, "shared cell", map[string]string{
			"test_a.py": imp + "shared = {'v': 1}\ncases = [('a', shared), ('b', shared)]\nmutate(cases[0][1])\n@pytest.mark.parametrize('name,obj', cases)\ndef test_s(name, obj): pass\n",
		}, "test_a.py", 0)

		// 8. Writes to table: append, sort, replace.
		for name, write := range map[string]string{
			"replace": "cases[0] = (3,)",
			"append":  "cases.append((3,))",
			"sort":    "cases.sort()",
		} {
			checkTable(t, "py write "+name, map[string]string{
				"test_a.py": imp + "cases = [(1,), (2,)]\n" + write + "\n@pytest.mark.parametrize('x', cases)\ndef test_s(x): pass\n",
			}, "test_a.py", 0)
		}
	})

	t.Run("go", func(t *testing.T) {
		t.Parallel()
		const head = "package p\nimport \"testing\"\ntype item struct{ v int }\ntype tc struct{ name string; obj *item }\n"

		subtest := func(name, src string) *Test {
			t.Helper()
			tests, _, err := discoverIn(t, frameworks.Builtin(), "a_test.go", map[string]string{"a_test.go": head + src})
			if err != nil {
				t.Fatalf("%s: err=%v", name, err)
			}
			for _, x := range tests {
				if x.Parent != nil {
					return x
				}
			}
			t.Fatalf("%s: no subtest found in %v", name, tests)
			return nil
		}

		// 1. Scalar cells in local table.
		sub := subtest("scalars", `func TestS(t *testing.T) {
	cases := []struct{ name string; want int }{{name: "a", want: 1}, {name: "b", want: 2}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { _ = c.want })
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go scalars: got %d rows", len(sub.Rows))
		}
		assertNoDoubt(t, "go scalars", sub.Rows)

		// 3. Row struct passed in Go: value-copied record stays known for scalars.
		sub = subtest("row passed", `var pkgCases = []tc{{name: "a", obj: &item{v: 1}}, {name: "b", obj: &item{v: 2}}}
func TestS(t *testing.T) {
	for _, c := range pkgCases {
		mutate(c)
		t.Run(c.name, func(t *testing.T) { _ = c.obj })
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go row passed: expected 2 rows (struct copied), got %d unknown=%v gaps=%q", len(sub.Rows), sub.RowsUnknown, gaps(sub))
		}
		assertCellDoubt(t, "go row passed row0", sub.Rows[0].Cells[0], true)

		// 4. Slice passed: stays unknown.
		sub = subtest("slice passed", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}}
	mutate(cases)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { _ = c.obj })
	}
}`)
		if !sub.RowsUnknown {
			t.Errorf("go slice passed: expected unknown rows, got %d", len(sub.Rows))
		}

		// 7. Package-level table with passed cell: doubt kept at row start.
		sub = subtest("pkg table", `var cases = []tc{{name: "a", obj: &item{v: 1}}}
func TestS(t *testing.T) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { mutate(c.obj) })
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go pkg table: expected 1 row, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go pkg table row0", sub.Rows[0].Cells[0], true)

		// 8. Writes to table: index write, append, sort.
		for name, write := range map[string]string{
			"replace": "cases[0].obj = nil",
			"append":  "cases = append(cases, tc{name: \"b\"})",
			"sort":    "sort(cases)",
		} {
			sub = subtest("write "+name, "func TestS(t *testing.T) {\n\tcases := []tc{{name: \"a\", obj: &item{v: 1}}}\n\t"+write+"\n\tfor _, c := range cases {\n\t\tt.Run(c.name, func(t *testing.T) { _ = c.obj })\n\t}\n}")
			if !sub.RowsUnknown {
				t.Errorf("go write %s: expected unknown rows, got %d", name, len(sub.Rows))
			}
		}

		// 10. Fresh local cell only mutated inside its own row body: no doubt at row start.
		sub = subtest("fresh local", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_ = c.obj.v
			mutate(c.obj)
			_ = c.obj.v
		})
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go fresh local: expected 1 row, got %d", len(sub.Rows))
		}
		assertNoDoubt(t, "go fresh local", sub.Rows)

		// 11. Body reaches another row via table name: must doubt at row start.
		sub = subtest("body names table", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}, {name: "b", obj: &item{v: 2}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_ = c.obj.v
			mutate(cases[1].obj)
		})
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go body names table: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go body names table row1", sub.Rows[1].Cells[0], true)

		// 12. Nested loop runs same row more than once: must doubt at row start.
		sub = subtest("nested loop", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}}
	for _, mode := range []string{"x", "y"} {
		for _, c := range cases {
			t.Run(mode+c.name, func(t *testing.T) {
				_ = c.obj.v
				mutate(c.obj)
			})
		}
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go nested loop: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go nested loop row0 mode", sub.Rows[0].Cells[0], false)
		assertCellDoubt(t, "go nested loop row0 c", sub.Rows[0].Cells[1], true)
		assertCellDoubt(t, "go nested loop row1 c", sub.Rows[1].Cells[1], true)

		// 13. Second local alias inside body of single local loop: stays precise (no row-start doubt).
		sub = subtest("alias inside body", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := c.obj
			mutate(x)
		})
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go alias inside body: expected 1 row, got %d", len(sub.Rows))
		}
		assertNoDoubt(t, "go alias inside body", sub.Rows)

		// 14. Alias of table inside body mutating another row: must keep row-start doubt.
		sub = subtest("table alias", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}, {name: "b", obj: &item{v: 2}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			alias := cases
			mutate(alias[1].obj)
		})
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go table alias: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go table alias row1", sub.Rows[1].Cells[0], true)

		// 15. Nested copied struct containing a slice: slice inside struct inside struct must be doubted.
		sub = subtest("nested copied struct", `type inner struct{ s []int }
type outer struct{ name string; in inner }
var nestedCases = []outer{{name: "a", in: inner{s: []int{1}}}}
func TestS(t *testing.T) {
	for _, c := range nestedCases {
		t.Run(c.name, func(t *testing.T) { mutate(c) })
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go nested copied struct: expected 1 row, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go nested copied struct row0", sub.Rows[0].Cells[0], true)

		// 16. Field passed before t.Run keeps the row with the doubted field marked.
		sub = subtest("field passed read in title", `type tagged struct{ name string; tags []string }
func TestS(t *testing.T) {
	cases := []tagged{{name: "a", tags: []string{"x"}}}
	for _, c := range cases {
		mutate(c.tags)
		t.Run(c.tags[0], func(t *testing.T) {})
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go field passed read in title: expected 1 row, got %d unknown=%v gaps=%q", len(sub.Rows), sub.RowsUnknown, gaps(sub))
		}
		assertCellDoubt(t, "go field passed read in title row0", sub.Rows[0].Cells[0], true)
		sub = subtest("field passed disjoint title", `type tagged struct{ name string; tags []string }
func TestS(t *testing.T) {
	cases := []tagged{{name: "a", tags: []string{"x"}}}
	for _, c := range cases {
		setup(c.tags)
		t.Run(c.name, func(t *testing.T) { _ = c.tags })
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go field passed disjoint title: expected 1 row, got %d unknown=%v gaps=%q", len(sub.Rows), sub.RowsUnknown, gaps(sub))
		}
		assertCellDoubt(t, "go field passed disjoint title row0", sub.Rows[0].Cells[0], true)

		// 17. Every writing use is checked, regardless of call order.
		sub = subtest("two calls safe first", `type inCase struct{ name string; in *item }
func TestS(t *testing.T) {
	cases := []inCase{{name: "a", in: &item{v: 1}}, {name: "b", in: &item{v: 2}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mutate(c.in)
			mutate(cases[1].in)
		})
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go two calls safe first: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go two calls safe first row1", sub.Rows[1].Cells[0], true)

		sub = subtest("two calls unsafe first", `type inCase struct{ name string; in *item }
func TestS(t *testing.T) {
	cases := []inCase{{name: "a", in: &item{v: 1}}, {name: "b", in: &item{v: 2}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mutate(cases[1].in)
			mutate(c.in)
		})
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go two calls unsafe first: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go two calls unsafe first row1", sub.Rows[1].Cells[0], true)

		// 18. Item stored in a variable declared outside the loop body loses its loop route.
		sub = subtest("item escapes loop parallel", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}, {name: "b", obj: &item{v: 2}}}
	var last *item
	for _, c := range cases {
		last = c.obj
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_ = c.obj
			mutate(last)
		})
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go item escapes loop parallel: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go item escapes loop parallel row0", sub.Rows[0].Cells[0], true)
		assertCellDoubt(t, "go item escapes loop parallel row1", sub.Rows[1].Cells[0], true)

		// 19. Item stored in a variable declared inside the loop body stays precise.
		sub = subtest("item stays in loop body", `func TestS(t *testing.T) {
	cases := []tc{{name: "a", obj: &item{v: 1}}}
	for _, c := range cases {
		local := c.obj
		t.Run(c.name, func(t *testing.T) {
			mutate(local)
		})
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go item stays in loop body: expected 1 row, got %d", len(sub.Rows))
		}
		assertNoDoubt(t, "go item stays in loop body", sub.Rows)

		// 20. Method call on a cell keeps the row with doubt.
		sub = subtest("method on cell", `type eq struct{ name string; want *item }
func TestS(t *testing.T) {
	cases := []eq{{name: "a", want: &item{v: 1}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.want.Equal(1) })
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go method on cell: expected 1 row, got %d", len(sub.Rows))
		}
		assertNoDoubt(t, "go method on cell local", sub.Rows)

		sub = subtest("method on pkg cell", `type eq struct{ name string; want *item }
var eqCases = []eq{{name: "a", want: &item{v: 1}}}
func TestS(t *testing.T) {
	for _, c := range eqCases {
		t.Run(c.name, func(t *testing.T) { c.want.Equal(1) })
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go method on pkg cell: expected 1 row, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go method on pkg cell row0", sub.Rows[0].Cells[0], true)

		// 21. Non-fresh cells (&base, get(), &item{next: base}) keep row-start doubt
		// even when their source nodes differ per row.
		sub = subtest("same &base cell", `type inCase struct{ name string; in *item }
var base = item{v: 1}
func TestS(t *testing.T) {
	cases := []inCase{{name: "a", in: &base}, {name: "b", in: &base}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { mutate(c.in) })
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go same &base cell: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go same &base cell row0", sub.Rows[0].Cells[0], true)
		assertCellDoubt(t, "go same &base cell row1", sub.Rows[1].Cells[0], true)

		sub = subtest("get() cell", `type inCase struct{ name string; in *item }
var base = item{v: 1}
func get() *item { return &base }
func TestS(t *testing.T) {
	cases := []inCase{{name: "a", in: get()}, {name: "b", in: get()}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { mutate(c.in) })
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go get() cell: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go get() cell row0", sub.Rows[0].Cells[0], true)
		assertCellDoubt(t, "go get() cell row1", sub.Rows[1].Cells[0], true)

		sub = subtest("name inside fresh struct", `type node struct{ next *item }
type nodeCase struct{ name string; in *node }
var base = &item{v: 1}
func TestS(t *testing.T) {
	cases := []nodeCase{{name: "a", in: &node{next: base}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { mutate(c.in) })
	}
}`)
		if len(sub.Rows) != 1 {
			t.Fatalf("go name inside fresh struct: expected 1 row, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go name inside fresh struct row0", sub.Rows[0].Cells[0], true)

		sub = subtest("row holding &base", `type inCase struct{ name string; in *item }
var base = item{v: 1}
func TestS(t *testing.T) {
	cases := []inCase{{name: "a", in: &base}, {name: "b", in: &base}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { mutate(c) })
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go row holding &base: expected 2 rows, got %d", len(sub.Rows))
		}
		assertCellDoubt(t, "go row holding &base row0", sub.Rows[0].Cells[0], true)
		assertCellDoubt(t, "go row holding &base row1", sub.Rows[1].Cells[0], true)

		sub = subtest("fresh struct literal safe twin", `type inCase struct{ name string; in *item }
func TestS(t *testing.T) {
	cases := []inCase{{name: "a", in: &item{v: 1}}, {name: "b", in: &item{v: 2}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { mutate(c.in) })
	}
}`)
		if len(sub.Rows) != 2 {
			t.Fatalf("go fresh struct literal safe twin: expected 2 rows, got %d", len(sub.Rows))
		}
		assertNoDoubt(t, "go fresh struct literal safe twin", sub.Rows)
	})
}

func findSubtest(t *testing.T, path, src string) *Test {
	t.Helper()
	tests, _, err := discoverIn(t, frameworks.Builtin(), path, map[string]string{path: src})
	if err != nil {
		t.Fatalf("%s: err=%v", path, err)
	}
	for _, x := range tests {
		if x.Parent != nil {
			return x
		}
	}
	t.Fatalf("%s: no subtest found in %v", path, tests)
	return nil
}

func assertNoDoubt(t *testing.T, label string, rows []Row) {
	t.Helper()
	for i, r := range rows {
		for j, c := range r.Cells {
			if len(c.Doubt) > 0 {
				t.Errorf("%s row %d cell %d: expected no doubt, got %v", label, i, j, c.Doubt)
			}
		}
	}
}

func assertCellDoubt(t *testing.T, label string, c Cell, want bool) {
	t.Helper()
	if (len(c.Doubt) > 0) != want {
		t.Errorf("%s: got doubt=%v (%d entries), want %v", label, len(c.Doubt) > 0, len(c.Doubt), want)
	}
}
