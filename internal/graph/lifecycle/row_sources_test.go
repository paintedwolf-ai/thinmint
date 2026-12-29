package lifecycle

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// TestWebRows reads source by the rows that come with thinmint. pw, v, b, n, j
// and tape stand for the modules of the runners.
func TestWebRows(t *testing.T) {
	t.Parallel()
	const (
		extended = `const test = pw.test.extend({}); `
		body     = `, () => {})`
	)
	for source, want := range map[string]string{
		extended + `test("a"` + body:                                                                "a runs",
		extended + `test.skip("a"` + body:                                                           "a never",
		extended + `test.describe("s", () => { test("a"` + body + ` })`:                             "s/a runs",
		extended + `test.describe.skip("s", () => { test("a"` + body + ` })`:                        "s/a never",
		extended + `test.describe.serial.only("s", () => { test("a"` + body + ` })`:                 "s/a runs",
		extended + `test("a", () => { test.skip(x, "why") })`:                                       "a runs",
		`pw.test.describe.only("s", () => { pw.test("a", {tag: "x"}` + body + ` })`:                 "s/a runs",
		`const test = v.test.extend({}).extend({}); test("a"` + body:                                "a runs",
		`v.test("a", async () => {})`:                                                               "a runs", // the body starts with the call
		`v.test("a")`:                                                                               "a never",
		`v.test("a", {skip: true}` + body:                                                           "a never",
		`v.test("a", {skip: "why"}` + body:                                                          "a never",
		`v.test("a", {skip: false}` + body:                                                          "a runs",
		`v.test("a", {skip: x}` + body:                                                              "a unknown",
		`v.test("a", {skip: null}` + body:                                                           "a runs",
		`v.test("a", {skip: 0}` + body:                                                              "a runs",
		`n.test("a", {skip: false}` + body:                                                          "a runs",
		`n.test("a", {skip: 0}` + body:                                                              "a never",
		`v.test("a", {timeout: 5}` + body:                                                           "a runs",
		`v.test.skipIf(x)("a"` + body:                                                               "a when",
		`v.test.each([[1, 2], [3, 4]])("a", (x, y) => {})`:                                          "a runs",
		`v.it.todo("a")`:                                                                            "a never",
		`v.describe("s", () => { v.beforeEach(() => {}); v.it("a"` + body + ` })`:                   "s/a runs",
		`const test = b.test.extend({}); test.if(x)("a"` + body:                                     "a when",
		`test.each([1])("a", (x) => {})`:                                                            "a runs",
		`describe("s", () => { it("a"` + body + `; it.only("b"` + body + ` })`:                      "s/a never, s/b runs",
		`describe("s", () => { it("a"` + body + `; fit("b"` + body + ` })`:                          "s/a never, s/b runs",
		`describe("a", () => { it("x"` + body + ` }); fdescribe("b", () => { it("y"` + body + ` })`: "a/x never, b/y runs",
		`describe("a", () => { it("x"` + body + ` }); xdescribe("b", () => { it("y"` + body + ` })`: "a/x runs, b/y never",
		`xit("a"` + body:                                  "a never",
		`n.test("a", {skip: "why"}` + body:                "a never",
		`n.describe("s", () => { n.it("a"` + body + ` })`: "s/a runs",
		`tape.test("a", (t) => { t.end() })`:              "a runs",
		`tape.skip("a", (t) => { t.end() })`:              "a never",
	} {
		tree, err := syntax.Parse("a.test.ts", st.Surface(t, "ts"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		d := &double{
			imports: map[string]string{"pw": "@playwright/test", "v": "vitest", "b": "bun:test", "n": "node:test", "tape": "tape"},
			ambient: []string{"test", "it", "describe", "xit", "fit", "fdescribe", "xdescribe"},
			trees:   map[string]*syntax.Tree{"a.test.ts": tree},
		}
		tests, _ := discover(d, frameworks.Builtin(), nil, tree)
		var got []string
		for _, one := range tests {
			got = append(got, summary([]*Test{one}))
		}
		slices.Sort(got)
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, s, want)
		}
	}
}

// Markup in a test names elements and fragments, which call nothing.
func TestATestWithMarkup(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"elements":   "const Page = () => <div><h1>{x}</h1></div>; render(<Page a={x}><Page /></Page>)",
		"a fragment": "render(<><Page /></>)",
		"none":       "render(Page)",
	} {
		tree, err := syntax.Parse("a.test.tsx", st.Surface(t, "tsx"), []byte("v.it('a', () => { "+body+" })\n"))
		if err != nil {
			t.Fatal(err)
		}
		d := &double{imports: map[string]string{"v": "vitest"}, trees: map[string]*syntax.Tree{"a.test.tsx": tree}}
		tests, _ := discover(d, frameworks.Builtin(), nil, tree)
		if got := summary(tests); got != "a runs" {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

// A constant variable keeps its list, but not what is in the list. The list can
// be in another file, and have another name here.
func TestTablesThatAreChanged(t *testing.T) {
	t.Parallel()
	const kept = "const cases = [[make(1)], [make(2)]]\n"
	const one, imported = "v.test.each(cases)('a', (x) => {})\n", "v.test.each(rows)('a', (x) => {})\n"
	for name, c := range map[string]struct {
		source, other string
		rows          int // 0 if they are not known
	}{
		"kept":                           {kept + one, "", 2},
		"read by two tests":              {kept + one + "v.test.each(cases)('b', (x) => {})\n", "", 2},
		"read by a suite that skips":     {kept + one + "v.describe.skip.each(cases)('b', (x) => {})\n", "", 2},
		"one is added":                   {kept + "cases.push([make(3)])\n" + one, "", 0},
		"one is replaced":                {kept + "cases[0] = [make(3)]\n" + one, "", 0},
		"another list is changed":        {kept + "const more = []\nmore.push(make(3))\n" + one, "", 2},
		"given to a function":            {kept + "use(cases)\n" + one, "", 0},
		"under another name":             {kept + "const same = cases\nsame.push([make(3)])\n" + one, "", 0},
		"of another file":                {imported, kept, 2},
		"of another file, changed there": {imported, kept + "cases.push([make(3)])\n", 0},
		"of another file, changed here":  {"rows.push([make(3)])\n" + imported, kept, 0},
	} {
		source := "import * as v from 'vitest'\n"
		if c.other != "" {
			source += "import {cases as rows} from './cases'\n"
		}
		files := map[string]string{"a.test.ts": source + c.source}
		if c.other != "" {
			files["cases.ts"] = "export " + c.other
		}
		checkTable(t, name, files, "a.test.ts", c.rows)
	}
}

func checkTable(t *testing.T, name string, files map[string]string, path string, want int) []Row {
	t.Helper()
	tests, _, err := discoverIn(t, frameworks.Builtin(), path, files)
	if err != nil || len(tests) == 0 {
		t.Fatalf("%s: no test found, err=%v", name, err)
	}
	x := tests[0]
	if len(x.Rows) != want || x.RowsUnknown != (want == 0) || slices.ContainsFunc(x.Gaps, func(g Gap) bool { return g.Rows }) != (want == 0) {
		t.Fatalf("%s: %s has %d rows, unknown %t, gaps %q", name, x.Name, len(x.Rows), x.RowsUnknown, gaps(x))
	}
	return x.Rows
}

func TestTableConsumersAcrossFiles(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, table := range []string{"[[1],[2]]", "[[make(1)],[make(2)]]", "[{run:()=>1},{run:()=>2}]"} {
			for use, want := range map[string]struct {
				rows     int
				affected bool
			}{
				"const local = cases[0]":                {2, false},
				"test.each(cases)('also', x => {})":     {2, false},
				"cases[0] = [3]":                        {0, false},
				"cases.push([3])":                       {0, false},
				"const ref = cases; ref[1] = [4]":       {0, false},
				"change(cases)":                         {0, false},
				"test.skipIf(cases)('other', () => {})": {0, false},
			} {
				checkConsumers(t, ext, "each", table, use, want.rows, want.affected)
			}
		}
		checkConsumers(t, ext, "each", "[[1],[2]]", "change(cases[0][0])", 2, false)
		for _, value := range []string{"make(1)", "()=>1"} {
			for _, row := range []struct{ entry, neighbor, read string }{
				{value, "2", "cases[0]"},
				{"[" + value + "]", "[2]", "cases[0][0]"},
			} {
				for use, want := range map[string]struct {
					count    int
					affected bool
				}{
					"const x = " + row.read:            {2, false},
					"change(" + row.read + ")":         {2, true},
					"const x = " + row.read + ";x.y=1": {0, false},
					row.read + ".y.push(1)":            {2, true},
					"change(" + row.read + "[key])":    {2, true},
				} {
					checkConsumers(t, ext, "for", "["+row.entry+","+row.neighbor+"]", use, want.count, want.affected)
				}
			}
		}
		for _, table := range []string{"[[1],[2]]", "[[make(1)],[make(2)]]"} {
			for use, want := range map[string]struct {
				rows     int
				affected bool
			}{
				"cases[0][0] = compute(1)":         {0, false},
				"cases[0].push(2)":                 {2, true},
				"const row = cases[0]; row[0] = 3": {0, false},
				"change(cases[0])":                 {2, true},
			} {
				checkConsumers(t, ext, "each", table, use, want.rows, want.affected)
			}
		}
	}
}

func checkConsumers(t *testing.T, ext, method, table, use string, wantRows int, row0Affected bool) {
	t.Helper()
	path := "suite.test." + ext
	const runner = "import {test} from 'vitest';"
	rows := checkTable(t, ext+" "+table+" "+use, map[string]string{
		path:          runner + "import './edit'; import {cases as saved} from './data'; test." + method + "(saved)('checks', x => {})",
		"data." + ext: "export const cases=" + table,
		"edit." + ext: runner + "import {cases} from './data';" + use,
	}, path, wantRows)
	if wantRows == 0 {
		return
	}
	if len(rows) < 2 || len(rows[0].Cells) == 0 || len(rows[1].Cells) == 0 {
		t.Fatalf("%s %s %s: expected at least 2 rows with cells, got %+v", ext, table, use, rows)
	}
	hasDoubt0 := len(rows[0].Cells[0].Doubt) > 0
	hasDoubt1 := len(rows[1].Cells[0].Doubt) > 0
	if hasDoubt0 != row0Affected {
		t.Errorf("%s %s %s: row 0 cell 0 doubt=%v, want affected=%v", ext, table, use, rows[0].Cells[0].Doubt, row0Affected)
	}
	if hasDoubt1 {
		t.Errorf("%s %s %s: unaffected neighbor row 1 cell 0 unexpectedly got doubt=%v", ext, table, use, rows[1].Cells[0].Doubt)
	}
}

func TestTableArguments(t *testing.T) {
	t.Parallel()
	const columns = "import pytest\nnames=['x']\nrows=[(1,),(2,)]\n"
	const scalar = "import pytest, pytest_asyncio\nnames='x'\nrows=[1,2]\n"
	const test = "@pytest.mark.parametrize(names, rows, ids=['a','b'])\ndef test_first(x): pass\n"
	for next, tc := range map[string]struct {
		data  string
		count int
	}{
		"@pytest.mark.parametrize(names,rows, ids=['c','d'])\ndef test_other(x): pass":   {columns, 2},
		"@pytest.mark.parametrize('y',[1], ids=names)\ndef test_other(y): pass":          {columns, 2},
		"@pytest.mark.parametrize('y',[3,4], ids=rows)\ndef test_other(y): pass":         {scalar, 2},
		"@pytest.mark.parametrize('y',rows,ids=rows)\ndef test_other(y): pass":           {scalar, 2},
		"@pytest.mark.parametrize('x',rows,indirect=names)\ndef test_other(x): pass":     {columns, 0},
		"@pytest.fixture(params=rows,ids=rows)\ndef resource(request): pass":             {scalar, 2},
		"@pytest_asyncio.fixture(params=[3,4],ids=rows)\ndef resource(request): pass":    {scalar, 2},
		"@pytest_asyncio.fixture(params=[3,4],detail=rows)\ndef resource(request): pass": {scalar, 0},
		"@pytest.mark.parametrize('x',rows,False,rows)\ndef test_other(x): pass":         {scalar, 2},
		"@pytest.mark.parametrize('x',rows,detail=rows)\ndef test_other(x): pass":        {columns, 0},
		"@pytest.fixture(rows,params=rows)\ndef resource(request): pass":                 {columns, 0},
		"names.append('z')": {columns, 0},
		"rows.append(3)":    {columns, 0},
	} {
		checkTable(t, next, map[string]string{"test_rows.py": tc.data + test + next + "\n"}, "test_rows.py", tc.count)
	}
}

func TestTableLabels(t *testing.T) {
	t.Parallel()
	set := lifecycleTables(t, `framework: one
surfaces: [py]
bind: [{import: plugin}]
names:
  case:
    by: call
    registers: test
    title: {argument: 0}
    body: {argument: 1}
    rows: {source: values, at: {argument: 2}, labels: {argument: ids}}
`)
	tests, _, err := discoverIn(t, set, "", map[string]string{"a.py": `import plugin
choices = ["first", "second"]
plugin.case("rows", lambda a: a, choices, ids=choices)
`})
	if err != nil || len(tests) != 1 {
		t.Fatalf("%v, %v", tests, err)
	}
	x := tests[0]
	var selection []string
	for _, a := range x.Assumed {
		if a.Reason == NothingSelects {
			selection = append(selection, a.Name)
		}
	}
	if x.RowsUnknown || len(x.Rows) != 2 || !slices.Equal(selection, []string{"ids"}) {
		t.Fatalf("rows %d open %t, assumptions %v", len(x.Rows), x.RowsUnknown, x.Assumed)
	}
	for _, bad := range []values{{"labels": values{"position": 2}}, {"label": argument(2)}} {
		bad["source"], bad["at"] = "values", argument(3)
		if _, err := wordFacts(t, values{"registers": "test", "by": "call", "body": argument(1), "rows": bad}); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestPytestAsyncioFixtureLabels(t *testing.T) {
	t.Parallel()
	const source = `import pytest, pytest_asyncio
data = [1, 2]
labels = ['first', 'second']
@pytest.mark.parametrize('x', labels)
def test_uses_labels(x): pass
@pytest_asyncio.fixture(params=data, ids=labels)
def resource(request): pass
`
	// Built-in pytest_asyncio.fixture preserves distinct labels passed to ids=.
	checkTable(t, "builtin ids distinct from params", map[string]string{"test_rows.py": source}, "test_rows.py", 2)

	// Negative control: an unannotated keyword on pytest_asyncio.fixture lets labels escape.
	escaped := strings.Replace(source, "ids=labels", "detail=labels", 1)
	checkTable(t, "builtin unannotated kw escapes", map[string]string{"test_rows.py": escaped}, "test_rows.py", 0)

	// Control sensitivity: dropping labels: {argument: ids} from a fixture table causes labels to escape.
	const baseTable = `framework: custom_async
surfaces: [py]
bind: [{import: custom_asyncio}]
names:
  fixture:
    registers: provider
    by: annotation
    title: [{argument: name}]
    runs_at: yield
    through: parameter
    matched: name
    searched: [class, file, conftest.py]
    options:
    - {at: {argument: params}, not: [{literal: "null"}], then: {rows: {source: values, at: {argument: params}%s}}}
`
	customSrc := strings.ReplaceAll(source, "pytest_asyncio", "custom_asyncio")
	for _, tc := range []struct {
		name      string
		labelSpec string
		wantRows  int
	}{
		{"with labels annotation", ", labels: {argument: ids}", 2},
		{"without labels annotation", "", 0},
	} {
		tablePath := filepath.Join(t.TempDir(), "custom_async.yaml")
		if err := os.WriteFile(tablePath, []byte(fmt.Sprintf(baseTable, tc.labelSpec)), 0o600); err != nil {
			t.Fatal(err)
		}
		set, err := frameworks.Extended(tablePath)
		if err != nil {
			t.Fatalf("%s: Extended failed: %v", tc.name, err)
		}
		tests, _, err := discoverIn(t, set, "test_rows.py", map[string]string{"test_rows.py": customSrc})
		if err != nil || len(tests) != 1 {
			t.Fatalf("%s: tests=%v err=%v", tc.name, tests, err)
		}
		x := tests[0]
		if len(x.Rows) != tc.wantRows || x.RowsUnknown != (tc.wantRows == 0) {
			t.Fatalf("%s: got %d rows (unknown=%t), want %d", tc.name, len(x.Rows), x.RowsUnknown, tc.wantRows)
		}
	}
}

func TestNamedRowValues(t *testing.T) {
	t.Parallel()
	const path = "test_rows.py"
	files := func(args string) map[string]string {
		return map[string]string{
			path: "import pytest\nnames=['x']\nrows=[(False,)]\n@pytest.mark.parametrize(" + args + ")\ndef test_mode(x): pass\n",
		}
	}
	for args, whole := range map[string]bool{
		"' x, ', [(False,)]":              true,
		"['x'], [(False,)]":               false,
		"('x',), [[False]]":               false,
		"names, rows":                     false,
		"'x', [pytest.param(False)]":      false,
		"['x'], [pytest.param(False)]":    false,
		"['x'], [pytest.param((False,))]": true,
	} {
		tests, _, err := discoverIn(t, frameworks.Builtin(), path, files(args))
		if err != nil || len(tests) != 1 || len(tests[0].Rows) != 1 || len(tests[0].Rows[0].Cells) != 1 {
			t.Fatalf("%s: missing row: %v %v", args, tests, err)
		}
		cell := tests[0].Rows[0].Cells[0]
		v := cell.Value
		if cell.Name != "x" || (v.Kind() == syntax.Collection) != whole {
			t.Fatalf("%s: got %v", args, cell)
		}
		if whole {
			v = v.One(syntax.PartEntries).One(syntax.PartValue)
		}
		if v.Kind() != syntax.Literal || v.Literal().Form != "bool" || v.Literal().Value != "false" {
			t.Errorf("%s: %v", args, v)
		}
	}
	for _, args := range []string{
		"names, [1,2]", "[' x '], [(False,)]", "['x',''], [(False,)]", "['x'], [(False,True)]",
		"['x'], [{'a':False}]", "['x'], [load()]", "['x'], [pytest.param(1,2)]",
	} {
		checkTable(t, args, files(args), path, 0)
	}
}

func TestArrayTableArguments(t *testing.T) {
	t.Parallel()
	for _, ext := range []string{"js", "ts", "tsx"} {
		path := "cases.test." + ext
		check := func(runner, body string, want ...string) {
			t.Helper()
			source := "import {test, describe} from '" + runner + "'; " + body
			tests, _, err := discoverIn(t, frameworks.Builtin(), path, map[string]string{path: source})
			if err != nil || len(tests) != 1 {
				t.Fatalf("%s %s: %v tests, %v", path, source, len(tests), err)
			}
			test := tests[0]
			if test.RowsUnknown != (want == nil) || len(test.Rows) != len(want) {
				t.Errorf("%s %s: %d rows, unknown %t, want %q", path, source, len(test.Rows), test.RowsUnknown, want)
				return
			}
			for i, row := range test.Rows {
				if len(row.Cells) != 1 || parameterName(row.Cells[0].Target) != "x" {
					t.Fatalf("%s row %d: wrong parameters %v", source, i, row.Cells)
				}
				n := row.Cells[0].Value
				if got := n.Tree().Source(n.Span()); got != want[i] {
					t.Errorf("%s %s row %d: x received %q, want %q", path, source, i, got, want[i])
				}
			}
		}
		for _, runner := range []string{"@jest/globals", "vitest"} {
			check(runner, "test.each([[1],[2]])('%s', x=>{})", "1", "2")
			check(runner, "test.each([1,[2]])('%s', x=>{})", "1", "[2]")
			check(runner, "test.each([[2],{x:1}])('$x', x=>{})", "[2]", "{x:1}")
			check(runner, "test.each([null,[],[1,2]])('edge', x=>{})", "null", "[]", "[1,2]")
			check(runner, "describe.each([[2],1])('group', x=>{test('reads',()=>{})})", "[2]", "1")
			check(runner, "test.each([[2],make()])('hidden', x=>{})")
			check(runner, "test.each([[2],make(),1])('whole', x=>{})", "[2]", "make()", "1")
			check(runner, "test.each([[2], ...more])('spread', x=>{})")
			check(runner, "test.each([{x:1}])('record', x=>{})", "{x:1}")
			check(runner, "test.each({a:[1]})('record', x=>{})")
			check(runner, "const rows={a:[1]};test.each(rows)('record', x=>{})")
			check(runner, "test.each('xyz')('text', x=>{})")
			check(runner, "test.each([1])('rest', (...x)=>{})")
			check(runner, "test.each([[1,2]])('rest', (a,...x)=>{})")
			check(runner, "test.each([[1]])('rest', (a,...x)=>{})")
			if ext != "js" {
				check(runner, "test.each([1])('rest', (...x:number[])=>{})")
				check(runner, "test.each([1])('regular', (x:number)=>{})", "1")
			}
			check(runner, "test.each([[2],,3])('sparse', x=>{})")
		}
		check("bun:test", "test.each([1,[2]])('single', x=>{})", "1", "2")
		check("vitest", "test.for([[1],[2]])('whole', x=>{})", "[1]", "[2]")
	}
}

func TestParameterTableSources(t *testing.T) {
	t.Parallel()
	const path = "test_cases.py"
	for _, tc := range []struct {
		names, table string
		rows         []string
	}{
		{"x", "'FD'", nil},
		{"x", "b'FD'", nil},
		{"x", "3", nil},
		{"x", "{'F':1,'D':2}", nil},
		{"x", "{'F':1,'F':2}", nil},
		{"x", "{'F','F'}", nil},
		{"x", "['F','D']", []string{"x='F'", "x='D'"}},
		{"x", "('F','D')", []string{"x='F'", "x='D'"}},
		{"x", "['FD',{'F':1},{'F','D'}]", []string{"x='FD'", "x={'F':1}", "x={'F','D'}"}},
		{"x,y", "{('F','D'):(1,2)}", nil},
		{"x,y", "{('F','D'),('F','D')}", nil},
		{"x,y", "[{'F':1,'D':2}]", nil},
		{"x,y", "['FD']", nil},
		{"x,y", "[('F',1),('D',2)]", []string{"x='F' y=1", "x='D' y=2"}},
		{"x,y", "(('F',1),('D',2))", []string{"x='F' y=1", "x='D' y=2"}},
	} {
		for _, table := range []string{tc.table, "rows"} {
			src := "import pytest\n"
			if table == "rows" {
				src += "rows=" + tc.table + "\n"
			}
			src += "@pytest.mark.parametrize('" + tc.names + "'," + table + ")\ndef test_data(" + tc.names + "): pass\n"
			rows := checkTable(t, src, map[string]string{path: src}, path, len(tc.rows))
			for i, row := range rows {
				var cells []string
				for _, c := range row.Cells {
					cells = append(cells, c.Name+"="+c.Value.Tree().Source(c.Value.Span()))
				}
				if got := strings.Join(cells, " "); got != tc.rows[i] {
					t.Errorf("%s: row %d got %q, want %q", src, i, got, tc.rows[i])
				}
			}
		}
	}
}
