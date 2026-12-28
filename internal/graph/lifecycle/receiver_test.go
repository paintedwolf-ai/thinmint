package lifecycle

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

const memberRows = `framework: two
surfaces: [js, py]
bind: [{base: plugin.Suite}]
names:
  Test: {registers: test, by: convention, convention: {prefix: Test, kind: member}}
  SetupTest: {registers: hook, by: convention, convention: {kind: member}, when: before, each: test}
`

const memberSuite = `framework: two
surfaces: [js, py]
bind: [{import: plugin}]
names:
  Suite: {registers: suite, by: base}
`

const functionRows = `framework: one
surfaces: [js, py]
bind: [{ambient: true}]
names:
  Test: {registers: test, by: convention, convention: {prefix: Test, kind: function}}
`

func TestMembersDeclaredOutsideTheirClass(t *testing.T) {
	t.Parallel()
	method := func(name, of string) *syntax.Draft {
		return with(st.Func(name, st.Name(name)), st.P(syntax.PartReceiver, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name("s")), st.P(syntax.PartType, st.Name(of)))))
	}
	for name, c := range map[string]struct {
		base   []*syntax.Draft
		want   string
		before string
	}{
		"a suite":       {[]*syntax.Draft{dotted("plugin.Suite")}, "Shop/TestA runs, TestB runs", "SetupTest"},
		"another class": {nil, "TestB runs", ""},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", class("Shop", c.base), method("SetupTest", "Shop"), method("TestA", "Shop"), st.Func("TestB"))
			tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin"}}, chainTables(t, memberRows, memberSuite, functionRows), nil, tree)
			if got := summary(tests); got != c.want {
				t.Errorf("%s in %s: got %q", name, surface, got)
			}
			if got := order(tests[0].Before); !strings.EqualFold(got, c.before) {
				t.Errorf("%s in %s: got before %q", name, surface, got)
			}
		}
	}
}

// A test that is found through an assumption is still a test, and says so.
func TestAnAssumptionIsKept(t *testing.T) {
	t.Parallel()
	guess := []resolve.Assumption{{Reason: resolve.PathNamesPackage, Name: "plugin"}}
	handle := functionRows[:strings.Index(functionRows, "  Test:")] + "  Test: {registers: test, by: convention, convention: {prefix: Test, kind: function, parameter: plugin.T}}\n"
	typed := with(st.Func("TestA"), st.P(syntax.PartParameters, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name("t")), st.P(syntax.PartType, dotted("plugin.T")))))
	call := st.Call(dotted("plugin.test"), text("TestA"), arrow(nil))
	method := with(st.Func("TestA"), st.P(syntax.PartReceiver, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name("s")), st.P(syntax.PartType, st.Name("Shop")))))
	for name, c := range map[string]struct {
		items   []*syntax.Draft
		assumed []resolve.Assumption
	}{
		"by a parameter's type":   {[]*syntax.Draft{typed}, guess},
		"by a call":               {[]*syntax.Draft{call}, guess},
		"by a base":               {[]*syntax.Draft{class("Shop", []*syntax.Draft{dotted("plugin.Suite")}), method}, guess},
		"nothing assumed, a type": {[]*syntax.Draft{typed}, nil},
		"nothing assumed, a call": {[]*syntax.Draft{call}, nil},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", c.items...)
			tests, _ := discover(&double{assumed: c.assumed, imports: map[string]string{"plugin": "plugin"}}, chainTables(t, memberRows, memberSuite, handle, optionRows), nil, tree)
			if len(tests) != 1 || !tests[0].Runs.Runs || !slices.Equal(tests[0].Assumed, c.assumed) {
				t.Errorf("%s in %s: got %+v", name, surface, tests)
			}
		}
	}
}

const launchedSuite = `framework: two
surfaces: [js, py]
bind: [{import: plugin}]
names:
  Suite: {registers: suite, by: base}
  Run: {registers: suite, by: call, within: {argument: 1}}
`

// Where a framework runs a suite by a call, one that no call names is not said
// to run.
func TestASuiteThatACallRuns(t *testing.T) {
	t.Parallel()
	suite := func(name string, base string) *syntax.Draft {
		return class(name, []*syntax.Draft{dotted(base)}, st.Func("Test"+name))
	}
	run := func(what string) *syntax.Draft {
		return st.Call(dotted("plugin.Run"), st.Name("t"), st.Call(st.Name(what)))
	}
	for name, c := range map[string]struct {
		here, there []*syntax.Draft
		want        string
	}{
		"in the file":     {[]*syntax.Draft{suite("Shop", "plugin.Suite"), run("Shop")}, nil, "Shop/TestShop runs"},
		"another class":   {[]*syntax.Draft{suite("Shop", "plugin.Suite"), suite("Cart", "plugin.Suite"), run("Cart")}, nil, "Shop/TestShop unknown, Cart/TestCart runs"},
		"a class from it": {[]*syntax.Draft{suite("Shop", "plugin.Suite"), suite("Cart", "Shop"), run("Cart")}, nil, "Shop/TestShop runs, Cart/TestCart runs"},
		"no call":         {[]*syntax.Draft{suite("Shop", "plugin.Suite")}, nil, "Shop/TestShop unknown"},
		"without a class": {[]*syntax.Draft{suite("Shop", "plugin.Suite"), st.Call(dotted("plugin.Run"), st.Name("t"))}, nil, "Shop/TestShop unknown"},
		"in another file": {[]*syntax.Draft{suite("Shop", "plugin.Suite")}, []*syntax.Draft{run("Shop")}, "Shop/TestShop runs"},
		"not known what":  {[]*syntax.Draft{suite("Shop", "plugin.Suite"), run("other")}, nil, "Shop/TestShop unknown"},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", c.here...)
			trees := map[string]*syntax.Tree{"a": tree, "b": st.File(t, st.Surface(t, surface), "b", c.there...)}
			tests, _ := discover(&double{trees: trees, imports: map[string]string{"plugin": "plugin"}}, chainTables(t, memberRows, launchedSuite), nil, tree)
			if got := summary(tests); got != c.want {
				t.Errorf("%s in %s: got %q", name, surface, got)
			}
		}
	}
}

const handleRows = `framework: one
surfaces: [js, py]
bind: [{provided: plugin.T}]
names:
  Run: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}, through: parameter, matched: position, provides: plugin.T}
`

const handleTests = `framework: one
surfaces: [js, py]
bind: [{ambient: true}]
names:
  Test: {registers: test, by: convention, convention: {prefix: Test, kind: function, parameter: plugin.T}, through: parameter, matched: position, provides: plugin.T}
`

// A subtest belongs to the test that calls it, also through a function that
// takes the handle. Where no test calls it, it is none.
func TestASubtestBelongsToItsCaller(t *testing.T) {
	t.Parallel()
	taking := func(name, typ string, body ...*syntax.Draft) *syntax.Draft {
		return with(st.Func(name, body...), st.P(syntax.PartParameters, st.N(syntax.Parameter, st.P(syntax.PartTarget, st.Name("t")), st.P(syntax.PartType, dotted(typ)))))
	}
	sub := func() *syntax.Draft { return st.Call(dotted("t.Run"), text("sub"), arrow([]string{"t"})) }
	call := func(name string) *syntax.Draft { return st.Call(st.Name(name), st.Name("t")) }
	for name, c := range map[string]struct {
		items []*syntax.Draft
		want  string
	}{
		"in the test":        {[]*syntax.Draft{taking("TestA", "plugin.T", sub())}, "TestA runs, TestA>sub runs"},
		"through a function": {[]*syntax.Draft{taking("TestA", "plugin.T", call("check")), taking("check", "plugin.T", sub())}, "TestA runs, TestA>sub runs"},
		"from two tests":     {[]*syntax.Draft{taking("TestA", "plugin.T", call("check")), taking("TestB", "plugin.T", call("check")), taking("check", "plugin.T", sub())}, "TestA runs, TestA>sub runs, TestB runs, TestB>sub runs"},
		"through two":        {[]*syntax.Draft{taking("TestA", "plugin.T", call("outer")), taking("outer", "plugin.T", call("check")), taking("check", "plugin.T", sub())}, "TestA runs, TestA>sub runs"},
		"calling itself":     {[]*syntax.Draft{taking("TestA", "plugin.T", call("check")), taking("check", "plugin.T", sub(), call("check"))}, "TestA runs, TestA>sub runs"},
		"called by none":     {[]*syntax.Draft{taking("TestA", "plugin.T"), taking("check", "plugin.T", sub())}, "TestA runs"},
		"without the handle": {[]*syntax.Draft{taking("TestA", "plugin.T", call("check")), taking("check", "plugin.Other", sub())}, "TestA runs"},
	} {
		for _, surface := range []string{"js", "py"} {
			tree := st.File(t, st.Surface(t, surface), "a", c.items...)
			tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin", "t": "plugin.T"}}, chainTables(t, handleRows, handleTests), nil, tree)
			var got []string
			for _, x := range tests {
				name := x.Name
				if x.Parent != nil {
					name = x.Parent.Name + ">" + name
				}
				got = append(got, name+" "+state(x.Runs))
			}
			if strings.Join(got, ", ") != c.want {
				t.Errorf("%s in %s: got %q", name, surface, got)
			}
		}
	}
}

// A decorator of the project's own can do anything to a test.
func TestADecoratorOfTheProject(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		marks []*syntax.Draft
		want  string
	}{
		"its own function": {[]*syntax.Draft{st.Name("guard")}, "test_a unknown"},
		"called":           {[]*syntax.Draft{st.Call(st.Name("guard"), num("1"))}, "test_a unknown"},
		"none":             {nil, "test_a runs"},
	} {
		tests, open := run(t, "py", "test_a.py", st.Func("guard"), with(st.Func("test_a"), on(c.marks...)), with(st.Func("helper"), on(c.marks...)))
		if got := summary(tests); got != c.want || len(open) != 0 {
			t.Errorf("%s: got %q, unclassified %v", name, got, open)
		}
	}
}

const givingRows = `framework: two
surfaces: [js, py]
bind: [{import: plugin}]
names:
  Suite: {registers: suite, by: base}
  give:
    by: annotation
    through: parameter
    matched: position
    provides: plugin.Double
    options: [{at: {argument: 1}, not: [], then: {through: context}}]
`

// Annotations that pass a value fill the parameters from the one nearest to the
// function outward, and those of the class come last.
func TestAnnotationsThatFillParameters(t *testing.T) {
	t.Parallel()
	give := func(args ...string) *syntax.Draft { return st.Call(dotted("plugin.give"), texts(args...)...) }
	for name, c := range map[string]struct {
		class, marks []*syntax.Draft
		params       []string
		want, gaps   string
	}{
		"one":                {nil, []*syntax.Draft{give("a")}, []string{"x"}, "x plugin.Double", ""},
		"two":                {nil, []*syntax.Draft{give("a"), give("b")}, []string{"x", "y"}, "x plugin.Double, y plugin.Double", ""},
		"with its value":     {nil, []*syntax.Draft{give("a", "b")}, []string{"x"}, "", unsupplied},
		"on the class":       {[]*syntax.Draft{give("a")}, []*syntax.Draft{give("b")}, []string{"x", "y"}, "x plugin.Double, y plugin.Double", ""},
		"no parameter left":  {nil, []*syntax.Draft{give("a"), give("b")}, []string{"x"}, "x plugin.Double", "an annotation fills a parameter that the test does not have"},
		"one parameter over": {nil, []*syntax.Draft{give("a")}, []string{"x", "y"}, "x plugin.Double", unsupplied},
	} {
		for _, surface := range []string{"js", "py"} {
			params := c.params
			if surface == "py" {
				params = append([]string{"self"}, params...)
			}
			shop := with(class("Shop", []*syntax.Draft{dotted("plugin.Suite")}, with(st.Func("TestA"), takes(params...), on(c.marks...))), on(c.class...))
			tree := st.File(t, st.Surface(t, surface), "a", shop)
			tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin"}}, chainTables(t, memberRows, givingRows), nil, tree)
			var got []string
			for _, in := range tests[0].Inputs {
				got = append(got, in.Name+" "+in.Provided)
			}
			if strings.Join(got, ", ") != c.want || gaps(tests[0]) != c.gaps || !tests[0].Runs.Runs {
				t.Errorf("%s in %s: got %q, gaps %q, %+v", name, surface, got, gaps(tests[0]), tests[0].Runs)
			}
		}
	}
}

// A test that is unknown always says why.
func TestAMarkThatCannotBeRead(t *testing.T) {
	t.Parallel()
	spread := func() *syntax.Draft {
		return st.Call(dotted("unittest.skipIf"), st.N(syntax.Argument, st.A(syntax.AttrSpread, "list"), st.P(syntax.PartValue, st.Name("condition"))))
	}
	const want = "whether a mark keeps the test from running is not known"
	base := []*syntax.Draft{dotted("unittest.TestCase")}
	for name, c := range map[string]struct {
		class, method []*syntax.Draft
		gaps          string
	}{
		"on the test":  {nil, []*syntax.Draft{spread()}, want},
		"on the class": {[]*syntax.Draft{spread()}, nil, want},
		"readable":     {nil, []*syntax.Draft{st.Call(dotted("unittest.skipIf"), flag("false"), text("why"))}, ""},
	} {
		tests, _ := run(t, "py", "test_a.py", with(class("Shop", base, with(st.Func("test_a"), takes("self"), on(c.method...))), on(c.class...)))
		if got := gaps(tests[0]); got != c.gaps || tests[0].Runs.Runs != (c.gaps == "") {
			t.Errorf("%s: got %+v, gaps %q", name, tests[0].Runs, got)
		}
	}
}

const firstRows = `framework: two
surfaces: [js, py]
bind: [{import: plugin}]
names:
  Suite: {registers: suite, by: base}
  early: {registers: hook, by: annotation, when: before, each: test, order: first}
  late: {registers: hook, by: annotation, when: before, each: test}
  leave: {registers: hook, by: annotation, when: after, each: test, order: first}
  close: {registers: hook, by: annotation, when: after, each: test}
  visible: {registers: hook, by: annotation, when: before, each: test, modifiers: [public]}
  only: {registers: hook, by: annotation, when: before, each: test, modifiers: [static]}
`

// A hook that a row puts first runs before the others of its class, wherever it
// stands, and one without the modifiers of its row does not run.
func TestFirstHooksAndModifiers(t *testing.T) {
	t.Parallel()
	hook := func(name, mark string, options ...st.Option) *syntax.Draft {
		return with(st.Func(name, st.Name(name)), append(options, on(dotted("plugin."+mark)))...)
	}
	for name, c := range map[string]struct {
		hooks         []*syntax.Draft
		before, after string
	}{
		"in order":         {[]*syntax.Draft{hook("a", "early"), hook("b", "late")}, "a b", ""},
		"written later":    {[]*syntax.Draft{hook("b", "late"), hook("a", "early")}, "a b", ""},
		"after the test":   {[]*syntax.Draft{hook("a", "leave"), hook("b", "close")}, "", "a b"},
		"public":           {[]*syntax.Draft{hook("a", "visible", st.F(syntax.IsPublic))}, "a", ""},
		"not public":       {[]*syntax.Draft{hook("a", "visible")}, "", ""},
		"with a modifier":  {[]*syntax.Draft{hook("a", "only", st.F(syntax.IsStatic))}, "a", ""},
		"without modifier": {[]*syntax.Draft{hook("a", "only")}, "", ""},
	} {
		for _, surface := range []string{"js", "py"} {
			items := append(slices.Clone(c.hooks), st.Func("TestA"))
			tree := st.File(t, st.Surface(t, surface), "a", class("Shop", []*syntax.Draft{dotted("plugin.Suite")}, items...))
			tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin"}}, chainTables(t, memberRows, firstRows), nil, tree)
			names := func(hooks []Hook) string {
				var out []string
				for _, h := range hooks {
					out = append(out, firstName(h.Body))
				}
				return strings.Join(out, " ")
			}
			if b, a := names(tests[0].Before), names(tests[0].After); b != c.before || a != c.after {
				t.Errorf("%s in %s: got %q before and %q after", name, surface, b, a)
			}
		}
	}
}

const sharedName = `framework: one
surfaces: [js, py]
bind: [{import: plugin}]
names:
  test: {registers: test, by: call, title: {argument: 0}, body: {argument: 1}}
`

// An annotation and a call with the same name each take their own row.
func TestAnAnnotationAndACallOfOneName(t *testing.T) {
	t.Parallel()
	mark := strings.Replace(sharedName[:strings.Index(sharedName, "  test:")], "framework: one", "framework: two", 1) + "  test: {registers: test, by: annotation}\n"
	for _, surface := range []string{"js", "py"} {
		tree := st.File(t, st.Surface(t, surface), "a", with(st.Func("adds"), on(dotted("plugin.test"))), st.Call(dotted("plugin.test"), text("called"), arrow(nil)))
		tests, _ := discover(&double{imports: map[string]string{"plugin": "plugin"}}, chainTables(t, sharedName, mark), nil, tree)
		if got := summary(tests); got != "adds runs, called runs" || tests[0].Framework != "two" || tests[1].Framework != "one" {
			t.Errorf("%s: got %q", surface, got)
		}
	}
}

// Ordinary function bodies need no call identities for annotation-only registration.
// A call can still contain a declaration, and a test can call a helper.
func TestAnnotationOnlyCalls(t *testing.T) {
	t.Parallel()
	const marks = `framework: marks
surfaces: [js, py]
bind: [{import: plugin}]
names:
  test: {registers: test, by: annotation}
`
	annotations := lifecycleTables(t, marks)
	both := lifecycleTables(t, marks, sharedName)
	for _, surface := range []string{"js", "py"} {
		queries := func(ordinary, top []*syntax.Draft, calls bool) int {
			marked := with(st.Func("adds"), on(dotted("plugin.test")))
			tree := st.File(t, st.Surface(t, surface), "a", append(top,
				st.Func("production", ordinary...),
				st.Call(st.Name("wrapper"), marked),
				st.Call(dotted("plugin.test"), text("called"), arrow(nil)))...)
			p := &countingNames{double: &double{imports: map[string]string{"plugin": "plugin"}, trees: map[string]*syntax.Tree{"a": tree}}}
			set, want := annotations, "adds runs"
			if calls {
				set, want = both, "adds runs, called runs"
			}
			tests, open := discover(p, set, nil, tree)
			if got := summary(tests); got != want || len(open) != 0 || tests[0].Framework != "marks" {
				t.Fatalf("%s: got %q, open %v, want %q", surface, got, open, want)
			}
			return p.queries
		}
		plain := queries(nil, nil, false)
		var work []*syntax.Draft
		for range 64 {
			work = append(work, st.Call(st.Name("work")))
		}
		if got := queries(work, nil, false); got != plain {
			t.Errorf("%s: calls in ordinary code changed lookups from %d to %d", surface, plain, got)
		}
		if queries(nil, work, false) <= plain {
			t.Errorf("%s: a top-level call may skip the file", surface)
		}
		queries(nil, nil, true)
	}

	// Calling a member can register a decorated local function even when
	// the framework has no call registrations or handles.
	const helper = `import plugin
class Scope:
    @plugin.test
    def outer(self):
        self.helper()
    def helper(self):
        @plugin.test
        def nested(): pass
`
	for _, source := range []string{helper, strings.Replace(helper, "        @plugin.test\n", "", 1)} {
		tests, open, err := discoverIn(t, annotations, "test_mark.py", map[string]string{"test_mark.py": source})
		if err != nil || len(open) != 0 || len(tests) == 0 || tests[0].Name != "outer" || !tests[0].Runs.Runs {
			t.Fatalf("tests %s, open %v, error %v", under(tests), open, err)
		}
		if source != helper {
			if len(tests) != 1 {
				t.Fatalf("unmarked local registered: %s", under(tests))
			}
			continue
		}
		children := slices.DeleteFunc(tests[1:], func(x *Test) bool { return x.Parent == nil })
		if len(children) != 1 || children[0].Parent != tests[0] || children[0].Name != "nested" || !children[0].Runs.Runs || len(children[0].Via) != 1 {
			t.Fatalf("expected one child registered through helper, got %s", under(children))
		}
	}
}

// A caller with no lifecycle rows can still hold a factory from another surface.
func TestFactoryFromAnotherSurface(t *testing.T) {
	t.Parallel()
	set := lifecycleTables(t, `framework: sample
surfaces: [ts]
bind: [{import: plugin}]
names:
  Choose:
    modifies: [tag]
    options:
    - {at: {argument: 0}, is: [true], then: {yields: factory}}
`)
	for _, tc := range []struct {
		flag *syntax.Draft
		open int
	}{
		{st.Call(st.Name("pending")), 1}, {flag("false"), 0},
	} {
		factory := st.File(t, st.Surface(t, "ts"), "factory.ts", st.Let("held", st.Call(dotted("plugin.Choose"), tc.flag)))
		caller := st.File(t, st.Surface(t, "js"), "uses.js", st.Call(st.Name("held")))
		d := &double{imports: map[string]string{"plugin": "plugin"}, trees: map[string]*syntax.Tree{"factory.ts": factory, "uses.js": caller}}
		tests, open := discover(d, set, nil, caller)
		if len(tests) != 0 || len(open) != tc.open || len(open) > 0 && open[0].Declaration.Tree() != caller {
			t.Fatalf("got %q and %v, want %d unresolved registrations in caller", summary(tests), open, tc.open)
		}
	}
}
