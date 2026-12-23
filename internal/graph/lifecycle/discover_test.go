package lifecycle

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// summary writes each test with whether it runs.
func summary(tests []*Test) string {
	var out []string
	for _, t := range tests {
		var names []string
		for _, s := range t.Scopes {
			names = append(names, s.Name)
		}
		out = append(out, strings.Join(append(names, t.Name), "/")+" "+state(t.Runs))
	}
	return strings.Join(out, ", ")
}

func TestRegistration(t *testing.T) {
	t.Parallel()
	pass := st.N(syntax.Block)
	member := func(name string) *syntax.Draft { return with(st.Func(name), takes("self")) }
	for name, c := range map[string]struct {
		surface, file string
		items         []*syntax.Draft
		want          string
	}{
		"a convention":                 {"py", "test_a.py", []*syntax.Draft{st.Func("test_a"), st.Func("helper")}, "test_a runs"},
		"inside another function":      {"py", "test_a.py", []*syntax.Draft{st.Func("helper", st.Func("test_a"))}, ""},
		"inside a test":                {"py", "test_a.py", []*syntax.Draft{class("TestA", nil, with(st.Func("test_a", st.Func("test_b")), takes("self")))}, "TestA/test_a runs"},
		"a file the runner skips":      {"py", "a.py", []*syntax.Draft{st.Func("test_a")}, ""},
		"a class by convention":        {"py", "test_a.py", []*syntax.Draft{class("TestA", nil, member("test_a"))}, "TestA/test_a runs"},
		"a class the convention omits": {"py", "test_a.py", []*syntax.Draft{class("TestA", nil, member("__init__"), member("test_a"))}, ""},
		"a class by base":              {"py", "a.py", []*syntax.Draft{class("A", []*syntax.Draft{dotted("unittest.TestCase")}, member("test_a"), member("check"))}, "A/test_a runs"},
		"a base in the tree": {"py", "a.py", []*syntax.Draft{
			class("Base", []*syntax.Draft{dotted("unittest.TestCase")}), class("A", []*syntax.Draft{st.Name("Base")}, member("test_a")),
		}, "A/test_a runs"},
		"another base":            {"py", "a.py", []*syntax.Draft{class("A", []*syntax.Draft{dotted("plugin.TestCase")}, member("test_a"))}, ""},
		"an annotation":           {"rs", "a.rs", []*syntax.Draft{with(st.Func("adds"), on(st.Name("test"))), st.Func("test_b")}, "adds runs"},
		"an imported annotation":  {"rs", "a.rs", []*syntax.Draft{with(st.Func("adds"), on(dotted("tokio.test")))}, "adds runs"},
		"async, with a runtime":   {"rs", "a.rs", []*syntax.Draft{with(st.Func("adds"), on(dotted("tokio.test")), st.F(syntax.IsAsync))}, "adds runs"},
		"async, nothing waits":    {"py", "test_a.py", []*syntax.Draft{with(st.Func("test_a"), st.F(syntax.IsAsync))}, "test_a unknown"},
		"nested calls":            {"rb", "a.rb", []*syntax.Draft{block("RSpec.describe", texts("A"), block("describe", texts("b"), block("it", texts("c"), pass)))}, "A/b/c runs"},
		"a call the file defines": {"rb", "a.rb", []*syntax.Draft{st.Func("it"), block("it", texts("c"), pass)}, ""},
		"a statement in a test":   {"rb", "a.rb", []*syntax.Draft{block("it", texts("a"), st.Call(st.Name("pending"), text("later")))}, "a runs"},
		"a call without a body":   {"rb", "a.rb", []*syntax.Draft{st.Call(st.Name("it"), text("later"))}, "later never"},
	} {
		tests, _ := run(t, c.surface, c.file, c.items...)
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestWhetherATestRuns(t *testing.T) {
	t.Parallel()
	condition := st.Dot(st.Name("sys"), "windows")
	branch := func(test *syntax.Draft) *syntax.Draft {
		return st.N(syntax.Branch, st.P(syntax.PartArms, st.N(syntax.Arm, st.P(syntax.PartTest, test), st.P(syntax.PartBody, st.Block(st.Func("test_a"))))))
	}
	for name, c := range map[string]struct {
		surface string
		items   []*syntax.Draft
		want    string
	}{
		"skipped":                   {"py", []*syntax.Draft{with(st.Func("test_a"), on(dotted("pytest.mark.skip")))}, "test_a never"},
		"tagged":                    {"py", []*syntax.Draft{with(st.Func("test_a"), on(st.Call(dotted("pytest.mark.filterwarnings"), text("error"))))}, "test_a runs"},
		"skipped if true":           {"py", []*syntax.Draft{with(st.Func("test_a"), on(st.Call(dotted("pytest.mark.skipif"), flag("true"))))}, "test_a never"},
		"skipped if false":          {"py", []*syntax.Draft{with(st.Func("test_a"), on(st.Call(dotted("pytest.mark.skipif"), flag("false"))))}, "test_a runs"},
		"skipped at times":          {"py", []*syntax.Draft{with(st.Func("test_a"), on(st.Call(dotted("pytest.mark.skipif"), condition)))}, "test_a when"},
		"skipped if a text says so": {"py", []*syntax.Draft{with(st.Func("test_a"), on(st.Call(dotted("pytest.mark.skipif"), text("x > 1"))))}, "test_a unknown"},
		"through a variable": {"py", []*syntax.Draft{
			st.Let("slow", st.Call(dotted("pytest.mark.skipif"), flag("true"))), with(st.Func("test_a"), on(st.Name("slow"))),
		}, "test_a never"},
		"a file mark":          {"py", []*syntax.Draft{st.Let("pytestmark", dotted("pytest.mark.skip")), st.Func("test_a")}, "test_a never"},
		"a list of marks":      {"py", []*syntax.Draft{st.Let("pytestmark", list(dotted("pytest.mark.skip"))), st.Func("test_a")}, "test_a never"},
		"another variable":     {"py", []*syntax.Draft{st.Let("mark", dotted("pytest.mark.skip")), st.Func("test_a")}, "test_a runs"},
		"under a condition":    {"py", []*syntax.Draft{branch(condition)}, "test_a when"},
		"under a false one":    {"py", []*syntax.Draft{branch(flag("false"))}, "test_a never"},
		"ignored":              {"rs", []*syntax.Draft{with(st.Func("a"), on(st.Name("test"), st.Name("ignore")))}, "a never"},
		"a skipped suite":      {"rb", []*syntax.Draft{block("xdescribe", texts("A"), block("it", texts("a")))}, "A/a never"},
		"skipped by an option": {"rb", []*syntax.Draft{block("it", []*syntax.Draft{text("a"), label("skip", text("later"))})}, "a never"},
		"focus on another":     {"rb", []*syntax.Draft{block("fit", texts("a")), block("it", texts("b"))}, "a runs, b never"},
		"focus on the suite":   {"rb", []*syntax.Draft{block("fdescribe", texts("A"), block("it", texts("a"))), block("it", texts("b"))}, "A/a runs, b never"},
		"an inner focus": {"rb", []*syntax.Draft{
			block("fdescribe", texts("A"), block("fit", texts("a")), block("it", texts("b"))),
		}, "A/a runs, A/b never"},
		"a shared body": {"rb", []*syntax.Draft{block("shared_examples", texts("A"), block("it", texts("a")))}, "A/a unknown"},
	} {
		tests, _ := run(t, c.surface, "test_a."+c.surface, c.items...)
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestExpectedFailure(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		surface string
		mark    *syntax.Draft
		expects int
		lenient string
	}{
		"must fail":     {"rs", st.Name("should_panic"), 1, ""},
		"tolerated":     {"py", dotted("pytest.mark.xfail"), 0, "runs"},
		"strict":        {"py", st.Call(dotted("pytest.mark.xfail"), label("strict", flag("true"))), 1, ""},
		"at times":      {"py", st.Call(dotted("pytest.mark.xfail"), dotted("sys.windows")), 0, "when"},
		"strict, times": {"py", st.Call(dotted("pytest.mark.xfail"), dotted("sys.windows"), label("strict", flag("true"))), 0, "when"},
		"not at all":    {"py", st.Call(dotted("pytest.mark.filterwarnings"), text("x")), 0, ""},
	} {
		marks := []*syntax.Draft{c.mark}
		if c.surface == "rs" {
			marks = append(marks, st.Name("test"))
		}
		tests, _ := run(t, c.surface, "test_a."+c.surface, with(st.Func("test_a"), on(marks...)))
		if len(tests) != 1 {
			t.Fatalf("%s: got %d tests", name, len(tests))
		}
		got := ""
		if v := tests[0].Lenient; v != nil {
			got = state(*v)
		}
		if len(tests[0].Expects) != c.expects || got != c.lenient {
			t.Errorf("%s: got %d expected failures, tolerated %q", name, len(tests[0].Expects), got)
		}
	}
}

func TestWhatMayBeATestIsReported(t *testing.T) {
	t.Parallel()
	tests, open := run(t, "rs", "a.rs", with(st.Func("a"), on(dotted("plugin.test"))), st.Func("b"))
	if len(tests) != 0 || len(open) != 1 || open[0].Declaration.Name() != "a" || open[0].Missing.Module != "plugin" {
		t.Errorf("got %d tests, unclassified %+v", len(tests), open)
	}
	tests, open = run(t, "py", "a.py", with(st.Func("a"), on(dotted("plugin.case"))))
	if len(tests) != 0 || len(open) != 1 {
		t.Errorf("got %d tests, unclassified %+v", len(tests), open)
	}
	tests, open = run(t, "py", "test_a.py", with(st.Func("test_a"), on(dotted("plugin.case"))))
	if len(tests) != 1 || len(open) != 0 || !strings.Contains(gaps(tests[0]), "annotation") || state(tests[0].Runs) != "unknown" {
		t.Errorf("got %d tests, unclassified %+v", len(tests), open)
	}
}

// A base that is not known may be the one that makes its members tests.
func TestAnUnknownBaseIsNotDropped(t *testing.T) {
	t.Parallel()
	method := with(st.Func("test_a"), takes("self"))
	for name, c := range map[string]struct {
		base string
		name string
		open int
	}{
		"not listed":        {"plugin.Case", "test_a", 1},
		"not declared":      {"Missing", "test_a", 1},
		"not a test's name": {"plugin.Case", "check", 0},
		"a base with a row": {"unittest.TestCase", "check", 0},
	} {
		member := *method
		member.Attrs = map[syntax.Attr]string{syntax.AttrName: c.name}
		tests, open := run(t, "py", "a.py", class("A", []*syntax.Draft{dotted(c.base)}, &member))
		if len(tests) != 0 || len(open) != c.open {
			t.Errorf("%s: got %d tests, unclassified %+v", name, len(tests), open)
		}
	}
}
