package lifecycle

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

const chainRows = `framework: %
surfaces: [js, py]
bind: [{ambient: true}]
names:
  test: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, yields: test, through: parameter, matched: position, provides: done}
  suite: {registers: suite, by: call, title: {argument: 0}, body: {argument: 1}, yields: suite}
  maybe: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, modifies: [focus], skip_when: unknown}
`

const linkRows = `framework: one
surfaces: [js, py]
bind: [{chain: test}]
names:
  skip: {modifies: [skip]}
  quick: {modifies: [tag]}
  each: {modifies: [rows], rows: {source: values, at: {argument: 0}, reach: position}, yields: test-each}
  extend: {modifies: [tag], yields: made}
`

const madeRows = `framework: one
surfaces: [js, py]
bind: [{chain: made}]
names:
  (): {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, yields: made}
  skip: {modifies: [skip]}
`

const eachRows = `framework: one
surfaces: [js, py]
bind: [{chain: test-each}]
names:
  (): {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, through: parameter, matched: position, provides: done}
`

const suiteRows = `framework: one
surfaces: [js, py]
bind: [{chain: suite}]
names:
  each: {modifies: [rows], rows: {source: values, at: {argument: 0}, reach: position}, yields: suite-each}
`

const suiteEachRows = `framework: one
surfaces: [js, py]
bind: [{chain: suite-each}]
names:
  (): {registers: suite, by: call, title: {argument: 0}, body: {argument: 1}}
`

func chainTables(t *testing.T, more ...string) *frameworks.Set {
	t.Helper()
	files := append([]string{strings.Replace(chainRows, "%", "one", 1), linkRows, eachRows, suiteRows, suiteEachRows, madeRows}, more...)
	return lifecycleTables(t, files...)
}

func lifecycleTables(t *testing.T, files ...string) *frameworks.Set {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"checks", "lifecycle"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for i, f := range files {
		if err := os.WriteFile(filepath.Join(dir, "lifecycle", string(rune('a'+i))+".yaml"), []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set, err := frameworks.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func arrow(params []string, body ...*syntax.Draft) *syntax.Draft {
	return with(st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(body...))), takes(params...))
}

func TestChains(t *testing.T) {
	t.Parallel()
	table := list(list(num("1"), num("2")), list(num("3"), num("4")))
	template := func(tag string) *syntax.Draft { return st.N(syntax.Template, st.P(syntax.PartTag, dotted(tag))) }
	for name, c := range map[string]struct {
		item   *syntax.Draft
		want   string
		rows   int
		inputs string
		gap    string
	}{
		"plain":                     {st.Call(dotted("test"), text("a"), arrow(nil)), "a runs", 0, "", ""},
		"a provided value":          {st.Call(dotted("test"), text("a"), arrow([]string{"done"})), "a runs", 0, "done=done", ""},
		"names that nothing calls":  {st.Call(dotted("test.quick.skip"), text("a"), arrow(nil)), "a never", 0, "", ""},
		"in another order":          {st.Call(dotted("test.skip.quick"), text("a"), arrow(nil)), "a never", 0, "", ""},
		"a link without a row":      {st.Call(dotted("test.odd"), text("a"), arrow(nil)), "a unknown", 0, "", unknownLink},
		"a link after the call":     {st.Call(st.Dot(st.Call(dotted("test"), text("a"), arrow(nil)), "skip")), "a never", 0, "", ""},
		"rows, then the test":       {st.Call(st.Call(dotted("test.each"), table), text("a"), arrow([]string{"x", "y"})), "a runs", 2, "", ""},
		"rows, then a value":        {st.Call(st.Call(dotted("test.each"), table), text("a"), arrow([]string{"x", "y", "end"})), "a runs", 2, "end=done", ""},
		"rows that are not known":   {st.Call(st.Call(dotted("test.each"), st.Name("odd")), text("a"), arrow([]string{"x"})), "a runs", 0, "", "the rows of the test are not known; " + unsupplied},
		"rows in a tagged template": {st.Call(template("test.each"), text("a"), arrow([]string{"x"})), "a runs", 0, "", "the rows of the test are not known; " + unsupplied},
		"rows of a suite":           {st.Call(st.Call(dotted("suite.each"), table), text("s"), arrow([]string{"x", "y"}, st.Call(dotted("test"), text("a"), arrow(nil)))), "s/a runs", 2, "", ""},
		"a suite without rows":      {st.Call(dotted("suite"), text("s"), arrow([]string{"x"}, st.Call(dotted("test"), text("a"), arrow(nil)))), "s/a runs", 0, "", unsupplied},
		"a suite with an odd link":  {st.Call(dotted("suite.odd"), text("s"), arrow(nil, st.Call(dotted("test"), text("a"), arrow(nil)))), "s/a unknown", 0, "", unknownLink},
		"a name with no row":        {st.Call(dotted("other.test"), text("a"), arrow(nil)), "", 0, "", ""},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", c.item)
			tests, _ := discover(&double{ambient: []string{"test", "suite"}}, chainTables(t), nil, tree)
			if got := summary(tests); got != c.want {
				t.Errorf("%s in %s: got %q, want %q", name, surface, got, c.want)
			}
			if len(tests) != 1 {
				continue
			}
			var inputs []string
			for _, in := range tests[0].Inputs {
				inputs = append(inputs, in.Name+"="+in.Provided)
			}
			if len(tests[0].Rows) != c.rows || strings.Join(inputs, " ") != c.inputs || gaps(tests[0]) != c.gap {
				t.Errorf("%s in %s: got %d rows, inputs %q, gaps %q", name, surface, len(tests[0].Rows), inputs, gaps(tests[0]))
			}
		}
	}
}

func TestFocusThatDependsOnAFlag(t *testing.T) {
	t.Parallel()
	tree := st.File(t, st.Surface(t, "js"), "a", st.Call(dotted("maybe"), text("a"), arrow(nil)), st.Call(dotted("test"), text("b"), arrow(nil)))
	tests, _ := discover(&double{ambient: []string{"test", "maybe"}}, chainTables(t), nil, tree)
	if got := summary(tests); got != "a runs, b unknown" {
		t.Errorf("got %q", got)
	}
}

func TestFrameworkIsWhatTheRegistrationsShare(t *testing.T) {
	t.Parallel()
	other := strings.Replace(chainRows, "%", "two", 1)
	only := "framework: two\nsurfaces: [js]\nbind: [{import: plugin}]\nnames:\n  suite: {registers: suite, by: call, title: {argument: 0}, body: {argument: 1}}\n"
	test := st.Call(dotted("test"), text("a"), arrow(nil))
	for name, c := range map[string]struct {
		tables []string
		item   *syntax.Draft
		want   string
	}{
		"one runner has the name":   {nil, test, "one"},
		"two have it":               {[]string{other}, test, ""},
		"the suite settles which":   {[]string{other, only}, st.Call(dotted("plugin.suite"), text("s"), arrow(nil, test)), "two"},
		"a suite that both of them": {[]string{other}, st.Call(dotted("suite"), text("s"), arrow(nil, test)), ""},
	} {
		tree := st.File(t, st.Surface(t, "js"), "a", c.item)
		tests, _ := discover(&double{ambient: []string{"test", "suite"}, imports: map[string]string{"plugin": "plugin"}}, chainTables(t, c.tables...), nil, tree)
		if len(tests) != 1 || tests[0].Framework != c.want {
			t.Errorf("%s: got %d tests, framework %q", name, len(tests), tests[0].Framework)
		}
	}
}

const optionRows = `framework: one
surfaces: [js, py]
bind: [{import: plugin}]
names:
  test:
  - {registers: test, by: call, body: {argument: 0}, takes: {types: [callable]}}
  - {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, takes: {types: [text, callable]}}
  - registers: test
    by: call
    title: {argument: 0}
    body: {argument: 2}
    takes: {types: [text, any, callable]}
    options:
    - {at: {argument: 1, member: skip}, is: [true], then: {modifies: [skip]}}
`

func TestAlternativesAndMembers(t *testing.T) {
	t.Parallel()
	record := func(name string, value *syntax.Draft) *syntax.Draft {
		return st.N(syntax.Collection, st.A(syntax.AttrForm, "map"), st.P(syntax.PartEntries, st.N(syntax.Entry, st.P(syntax.PartKey, text(name)), st.P(syntax.PartValue, value))))
	}
	for name, c := range map[string]struct {
		args []*syntax.Draft
		want string
	}{
		"a body alone":        {[]*syntax.Draft{arrow(nil)}, "test runs"},
		"a title":             {[]*syntax.Draft{text("a"), arrow(nil)}, "a runs"},
		"an option":           {[]*syntax.Draft{text("a"), record("skip", flag("true")), arrow(nil)}, "a never"},
		"an option not taken": {[]*syntax.Draft{text("a"), record("skip", flag("false")), arrow(nil)}, "a runs"},
		"another option":      {[]*syntax.Draft{text("a"), record("slow", flag("true")), arrow(nil)}, "a runs"},
		"no documented form":  {[]*syntax.Draft{num("1")}, "test unknown"},
		"an option not known": {[]*syntax.Draft{text("a"), record("skip", st.Name("odd")), arrow(nil)}, "a unknown"},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", st.Call(dotted("plugin.test"), c.args...))
			tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin"}}, chainTables(t, optionRows), nil, tree)
			if got := summary(tests); got != c.want {
				t.Errorf("%s in %s: got %q, want %q", name, surface, got, c.want)
			}
		}
	}
}

func TestAVariableThatHoldsAChain(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		value *syntax.Draft
		call  string
		want  string
	}{
		"called":            {st.Call(dotted("test.extend"), list()), "own", "a runs"},
		"with a link":       {st.Call(dotted("test.extend"), list()), "own.skip", "a never"},
		"another value":     {st.Call(dotted("other.extend"), list()), "own", ""},
		"a value not known": {st.Call(dotted("test.odd"), list()), "own", ""},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", st.Let("own", c.value), st.Call(dotted(c.call), text("a"), arrow(nil)))
			tests, _ := discover(&double{ambient: []string{"test"}}, chainTables(t), nil, tree)
			own := slices.DeleteFunc(tests, func(t *Test) bool { return t.Name != "a" })
			if got := summary(own); got != c.want {
				t.Errorf("%s in %s: got %q, want %q", name, surface, got, c.want)
			}
		}
	}
}

func TestARecordIsOneRowValue(t *testing.T) {
	t.Parallel()
	record := st.N(syntax.Collection, st.A(syntax.AttrForm, "map"), st.P(syntax.PartEntries, st.N(syntax.Entry, st.P(syntax.PartKey, text("size")), st.P(syntax.PartValue, num("1")))))
	for param, rows := range map[string]int{"x": 1, "size": 0} {
		tree := st.File(t, st.Surface(t, "js"), "a", st.Call(st.Call(dotted("test.each"), list(record)), text("a"), arrow([]string{param})))
		tests, _ := discover(&double{ambient: []string{"test"}}, chainTables(t), nil, tree)
		if len(tests) != 1 || len(tests[0].Rows) != rows || (len(tests[0].Gaps) > 0) != (rows == 0) {
			t.Errorf("%s: got %+v", param, tests)
		}
	}
}

const fuzzRows = `framework: one
surfaces: [js, py]
bind: [{import: plugin}]
names:
  fuzz: {registers: test, by: call, body: {argument: 0}, through: parameter, matched: position, provides: plugin.T, rows: {source: generated}}
`

func TestTheTypeSaysWhichParameterIsProvided(t *testing.T) {
	t.Parallel()
	typed := func(name string, typ *syntax.Draft) *syntax.Draft {
		p := st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name(name)))
		if typ != nil {
			st.P(syntax.PartType, typ)(p)
		}
		return p
	}
	for name, c := range map[string]struct {
		typ  *syntax.Draft
		want string
		gaps int
	}{
		"its type":     {dotted("plugin.T"), "t", 2},
		"another type": {dotted("plugin.U"), "", 3},
		"no type":      {nil, "", 3},
	} {
		body := with(arrow(nil), st.P(syntax.PartParameters, typed("t", c.typ), typed("value", nil)))
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", st.Call(dotted("plugin.fuzz"), body))
			tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin"}}, chainTables(t, fuzzRows), nil, tree)
			got := ""
			for _, in := range tests[0].Inputs {
				got += in.Name
			}
			if got != c.want || len(tests[0].Gaps) != c.gaps {
				t.Errorf("%s in %s: got input %q, gaps %q", name, surface, got, gaps(tests[0]))
			}
		}
	}
}

func TestHeldFactoryMember(t *testing.T) {
	t.Parallel()
	const factory = `framework: sample
surfaces: [go, py]
bind: [{import: %}]
names:
  Choose:
    modifies: [tag]
    options:
    - {at: {argument: 0}, is: [true], then: {yields: factory}}
`
	for _, c := range []struct{ file, module, source, on, off string }{
		{"spec.py", "toolkit", "import toolkit\nheld = toolkit.Choose(%)\nheld.member\n", "True", "False"},
		{"spec.go", "example.org/toolkit", `package spec
import toolkit "example.org/toolkit"
func check() {
    held := toolkit.Choose(%)
    _ = held.Member
}
`, "true", "false"},
	} {
		set := lifecycleTables(t, strings.Replace(factory, "%", c.module, 1))
		for flag, want := range map[string]int{"pending()": 1, c.on: 0, c.off: 0} {
			source := strings.Replace(c.source, "%", flag, 1)
			tests, open, err := discoverIn(t, set, "", map[string]string{c.file: source})
			if err != nil {
				t.Fatal(err)
			}
			if len(tests) != 0 || len(open) != want {
				t.Errorf("%s with %s: tests %q, open %+v, want %d unresolved registrations", c.file, flag, under(tests), open, want)
			} else if want == 1 && (open[0].Declaration.Kind() != syntax.Member || open[0].Missing.Binding.Name != "held") {
				t.Errorf("%s: want the member of the held factory, got %+v", c.file, open[0])
			}
		}
	}
}

type countingNames struct {
	*double
	queries int
}

func (d *countingNames) Identity(n syntax.Node) resolve.Identity {
	d.queries++
	return d.double.Identity(n)
}

func TestMemberAfterRegistration(t *testing.T) {
	t.Parallel()
	set := lifecycleTables(t, `framework: sample
surfaces: [py]
bind: [{import: plugin}]
names:
  spec: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}}
`)
	assumed := []resolve.Assumption{{Reason: "plugin import", Name: "api"}}
	queries := func(refs int) int {
		var items []*syntax.Draft
		for range refs {
			items = append(items, dotted("api.spec.detail"))
		}
		call := st.Call(dotted("api.spec"), text("active"), arrow(nil))
		tree := st.File(t, st.Surface(t, "py"), "spec.py", append(items, st.Dot(call, "detail"))...)
		p := &countingNames{double: &double{trees: map[string]*syntax.Tree{"spec.py": tree}, imports: map[string]string{"api": "plugin"}, assumed: assumed}}
		tests, open := discover(p, set, nil, tree)
		if len(open) != 0 || len(tests) != 1 || tests[0].Name != "active" {
			t.Fatalf("with %d references: tests %q, open %+v", refs, under(tests), open)
		}
		got := tests[0]
		if got.Declaration.Kind() != syntax.Member || !got.Body.Valid() || !slices.Equal(got.Assumed, assumed) || len(got.Gaps) != 1 || got.Gaps[0].At != got.Declaration {
			t.Errorf("with %d references: want the call's callback, import assumption and unresolved final member, got %+v", refs, got)
		}
		return p.queries
	}
	if plain, extra := queries(0), queries(100); extra != plain {
		t.Errorf("additional bare references changed identity requests from %d to %d", plain, extra)
	}
}
