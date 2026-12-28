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
