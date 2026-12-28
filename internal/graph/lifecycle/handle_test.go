package lifecycle

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

type handleQueries struct {
	*double
	types int
}

func (p *handleQueries) Type(n syntax.Node) resolve.Identity {
	p.types++
	return p.double.Type(n)
}

func TestPossibleHandleQueries(t *testing.T) {
	t.Parallel()
	const tests = `framework: sample
surfaces: [py]
bind: [{import: toolkit}]
names:
  spec: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}}
`
	const hooks = `framework: sample
bind: [{provided: token}]
names:
  cleanup: {registers: hook, by: call, when: after, each: test, order: reversed, body: {argument: 0}}
`
	for _, c := range []struct {
		surface, module string
		queries, gaps   int
	}{
		{"go", "token", 0, 0},
		{"py", "other", 1, 0},
		{"py", "token", 1, 1},
	} {
		set := lifecycleTables(t, tests, hooks+"surfaces: ["+c.surface+"]\n")
		body := arrow(nil, st.Call(st.Name("opaque"), st.Name("value")))
		call := st.Call(dotted("api.spec"), text("active"), body)
		tree := st.File(t, st.Surface(t, "py"), "spec.py", call)
		p := &handleQueries{double: &double{
			trees:   map[string]*syntax.Tree{"spec.py": tree},
			imports: map[string]string{"api": "toolkit", "value": c.module},
		}}
		found, open := discover(p, set, nil, tree)
		if len(open) != 0 || len(found) != 1 || len(found[0].Gaps) != c.gaps || p.types != c.queries {
			t.Errorf("%+v: tests %q, open %v, type queries %d", c, under(found), open, p.types)
		}
	}
}

func TestArrayTableTwoPositionalValuesAndDeclarationGaps(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "pairs.test." + ext
		for _, runner := range []string{"@jest/globals", "vitest"} {
			discoverOne := func(body string) *Test {
				t.Helper()
				source := "import {test, describe} from '" + runner + "'; " + body
				tests, _, err := discoverIn(t, frameworks.Builtin(), path, map[string]string{path: source})
				if err != nil || len(tests) != 1 {
					t.Fatalf("%s %s: %d tests, err=%v", path, body, len(tests), err)
				}
				return tests[0]
			}

			for _, body := range []string{
				"test.each([[1, 2], [3, 4]])('pair', (x, y) => {})",
				"describe.each([[1, 2], [3, 4]])('group', (x, y) => { test('reads', () => {}) })",
			} {
				test := discoverOne(body)
				hasRowGap := slices.ContainsFunc(test.Gaps, func(g Gap) bool { return g.Rows })
				if test.RowsUnknown || hasRowGap || len(test.Rows) != 2 {
					t.Fatalf("%s %s: unknown=%t rowGap=%t rows=%d", path, body, test.RowsUnknown, hasRowGap, len(test.Rows))
				}
				want := [][2][2]string{
					{{"x", "1"}, {"y", "2"}},
					{{"x", "3"}, {"y", "4"}},
				}
				for i, row := range test.Rows {
					if len(row.Cells) != 2 {
						t.Fatalf("%s %s row %d: got %d cells, want 2", path, body, i, len(row.Cells))
					}
					for j, cell := range row.Cells {
						gotName := parameterName(cell.Target)
						gotVal := cell.Value.Tree().Source(cell.Value.Span())
						if gotName != want[i][j][0] || gotVal != want[i][j][1] {
							t.Errorf("%s %s row %d cell %d: got (%s=%s), want (%s=%s)",
								path, body, i, j, gotName, gotVal, want[i][j][0], want[i][j][1])
						}
					}
				}
			}

			// Mixed whole-row fallback binds whole element to the first parameter without dropping rows.
			mixed := discoverOne("test.each([[1, 2], 5])('mixed', (x, y) => {})")
			hasMixedGap := slices.ContainsFunc(mixed.Gaps, func(g Gap) bool { return g.Rows })
			if mixed.RowsUnknown || hasMixedGap || len(mixed.Rows) != 2 || len(mixed.Rows[0].Cells) != 1 || len(mixed.Rows[1].Cells) != 1 {
				t.Fatalf("%s mixed: unknown=%t rowGap=%t rows=%+v", path, mixed.RowsUnknown, hasMixedGap, mixed.Rows)
			}
			for i, wantVal := range []string{"[1, 2]", "5"} {
				cell := mixed.Rows[i].Cells[0]
				if gotName := parameterName(cell.Target); gotName != "x" {
					t.Errorf("%s mixed row %d target = %q, want \"x\"", path, i, gotName)
				}
				if gotVal := cell.Value.Tree().Source(cell.Value.Span()); gotVal != wantVal {
					t.Errorf("%s mixed row %d = %q, want %q", path, i, gotVal, wantVal)
				}
			}

			// Unknown and variadic tables must carry both RowsUnknown and a declaration row gap.
			for _, bad := range []string{
				"test.each([1])('rest', (...x) => {})",
				"test.each([[1, 2]])('rest', (a, ...x) => {})",
				"test.each([[2], make()])('hidden', x => {})",
				"test.each([[2], ...more])('spread', x => {})",
			} {
				test := discoverOne(bad)
				hasRowGap := slices.ContainsFunc(test.Gaps, func(g Gap) bool { return g.Rows })
				if !test.RowsUnknown || len(test.Rows) != 0 || !hasRowGap {
					t.Errorf("%s %s: unknown=%t rows=%d rowGap=%t, want unknown=true rows=0 rowGap=true",
						path, bad, test.RowsUnknown, len(test.Rows), hasRowGap)
				}
			}
		}
	}
}

func TestMixedWidthRowLocalGapsAndForIdentity(t *testing.T) {
	t.Parallel()
	gapParams := func(gaps []Gap) []string {
		out := make([]string, len(gaps))
		for i, g := range gaps {
			out[i] = parameterName(g.At)
		}
		return out
	}

	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "rows.test." + ext
		readOne := func(body string) *Test {
			t.Helper()
			tests := read(t, map[string]string{file: "import { test, expect } from 'vitest';\n" + body + "\n"})
			if len(tests) != 1 {
				t.Fatalf("%s: got %d tests, want 1", ext, len(tests))
			}
			return tests[0]
		}

		for _, tc := range []struct {
			name     string
			body     string
			wantRows [][]string
		}{
			{
				name:     "short_then_full",
				body:     "test.each([[1], [2, false]])('runs', (item, ctx) => { expect(item).toEqual(1) })",
				wantRows: [][]string{{"ctx"}, {}},
			},
			{
				name:     "reversed_full_then_short",
				body:     "test.each([[2, false], [1]])('runs', (item, ctx) => { expect(item).toEqual(1) })",
				wantRows: [][]string{{}, {"ctx"}},
			},
			{
				name:     "multiple_short_rows",
				body:     "test.each([[1], [2, false], [3]])('runs', (item, ctx) => { expect(item).toEqual(1) })",
				wantRows: [][]string{{"ctx"}, {}, {"ctx"}},
			},
			{
				name:     "multiple_omitted_params",
				body:     "test.each([[1], [2, false, true]])('runs', (item, a, b) => { expect(item).toEqual(1) })",
				wantRows: [][]string{{"a", "b"}, {}},
			},
			{
				name:     "defaulted_second_param",
				body:     "test.each([[1], [2, true]])('runs', (item, ctx = false) => { expect(item).toEqual(1) })",
				wantRows: [][]string{{}, {}},
			},
		} {
			lt := readOne(tc.body)
			if len(lt.Gaps) != 0 || len(lt.Inputs) != 0 || len(lt.Rows) != len(tc.wantRows) {
				t.Fatalf("%s/%s: gaps=%d inputs=%d rows=%d", ext, tc.name, len(lt.Gaps), len(lt.Inputs), len(lt.Rows))
			}
			for i, want := range tc.wantRows {
				got := gapParams(lt.Rows[i].Gaps)
				if !slices.Equal(got, want) {
					t.Errorf("%s/%s row[%d]: gap params = %v, want %v", ext, tc.name, i, got, want)
				}
				for _, g := range lt.Rows[i].Gaps {
					if g.At.Span().Line != 2 || g.Rows || g.Values {
						t.Errorf("%s/%s row[%d]: gap site/flags = (line=%d rows=%t values=%t)", ext, tc.name, i, g.At.Span().Line, g.Rows, g.Values)
					}
				}
			}
		}

		variadicMixed := readOne("test.each([[1], [2, false]])('runs', (item, ...rest) => { expect(item).toEqual(1) })")
		if !variadicMixed.RowsUnknown || len(variadicMixed.Rows) != 0 || !slices.ContainsFunc(variadicMixed.Gaps, func(g Gap) bool { return g.Rows }) {
			t.Errorf("%s/variadic: expected RowsUnknown with declaration row gap, got unknown=%t rows=%d gaps=%d",
				ext, variadicMixed.RowsUnknown, len(variadicMixed.Rows), len(variadicMixed.Gaps))
		}
	}

	for _, ext := range []string{"ts", "tsx"} {
		src := "import { test, expect, type TestContext } from 'vitest';\ntest.for([false])('runs', (item: TestContext, ctx) => { if (ctx) expect(item).toEqual(ctx) })\n"
		tests := read(t, map[string]string{"for_id.test." + ext: src})
		if len(tests) != 1 {
			t.Fatalf("%s: got %d tests, want 1", ext, len(tests))
		}
		lt := tests[0]
		if len(lt.Gaps) != 0 || len(lt.Rows) != 1 || len(lt.Rows[0].Cells) != 1 || len(lt.Rows[0].Gaps) != 0 {
			t.Fatalf("%s: unexpected rows/gaps: gaps=%d rows=%+v", ext, len(lt.Gaps), lt.Rows)
		}
		if got := parameterName(lt.Rows[0].Cells[0].Target); got != "item" {
			t.Errorf("%s: row cell target = %q, want item", ext, got)
		}
		if len(lt.Inputs) != 1 || parameterName(lt.Inputs[0].Target) != "ctx" || lt.Inputs[0].Provided != "vitest.TestContext" {
			t.Errorf("%s: inputs = %+v, want single ctx vitest.TestContext", ext, lt.Inputs)
		}
	}
}
