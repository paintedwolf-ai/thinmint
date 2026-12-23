package lifecycle

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// order names the hooks by the first name each body reads.
func order(hooks []Hook) string {
	var out []string
	for _, h := range hooks {
		name := firstName(h.Body)
		if h.Shared {
			name += "*"
		}
		if h.Around.Valid() {
			name += "~"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func firstName(n syntax.Node) string {
	if n.Kind() == syntax.Name {
		return n.Name()
	}
	for _, c := range n.Children() {
		if s := firstName(c); s != "" {
			return s
		}
	}
	return ""
}

func TestHookOrder(t *testing.T) {
	t.Parallel()
	member := func(name, reads string) *syntax.Draft { return with(st.Func(name, st.Name(reads)), takes("self")) }
	hook := func(name, reads string, args ...*syntax.Draft) *syntax.Draft {
		return block(name, args, st.Name(reads))
	}
	junit := func(mark, reads string) *syntax.Draft {
		return with(st.Func(reads, st.Name(reads)), on(dotted("junit."+mark)))
	}
	unit := []*syntax.Draft{dotted("unittest.TestCase")}
	yielding := with(st.Func("db", st.Name("open"), st.N(syntax.Yield)), on(st.Call(dotted("pytest.fixture"), label("autouse", flag("true")))))
	unasked := func(body ...*syntax.Draft) *syntax.Draft {
		return with(st.Func("db", body...), takes("patch"), on(st.Call(dotted("pytest.fixture"), label("autouse", flag("true")))))
	}
	for name, c := range map[string]struct {
		surface       string
		items         []*syntax.Draft
		before, after string
	}{
		"base before derived": {"py", []*syntax.Draft{
			class("Base", unit, member("setUp", "base"), member("tearDown", "base_end")),
			class("A", []*syntax.Draft{st.Name("Base")}, member("setUpClass", "once"), member("tearDown", "end"), member("test_a", "x")),
		}, "once* base", "end"},
		"an override of both": {"py", []*syntax.Draft{
			class("Base", unit, member("setUp", "base")), class("A", []*syntax.Draft{st.Name("Base")}, member("setUp", "own"), member("test_a", "x")),
		}, "own", ""},
		"suites from the outside in": {"rb", []*syntax.Draft{
			block("describe", texts("A"), hook("before", "outer"), hook("after", "outer_end"), hook("before", "all", text("all")),
				block("describe", texts("B"), hook("after", "end1"), hook("after", "end2"), hook("before", "inner"), block("it", texts("c")))),
		}, "all* outer inner", "end2 end1 outer_end"},
		"a hook inside a test": {"rb", []*syntax.Draft{
			block("describe", texts("A"), block("it", texts("c"), hook("before", "inner"))),
		}, "", ""},
		"a class in a class": {"py", []*syntax.Draft{
			class("Outer", unit, member("setUp", "outer"), class("A", unit, member("setUp", "own"), member("test_a", "x"))),
		}, "own", ""},
		"a nested suite": {"java", []*syntax.Draft{
			class("Outer", nil, junit("BeforeEach", "outer"), with(class("Inner", nil, junit("BeforeEach", "inner"), junit("Test", "x")), on(dotted("junit.Nested")))),
		}, "outer inner", ""},
		"a class that is not nested": {"java", []*syntax.Draft{
			class("Outer", nil, junit("BeforeEach", "outer"), class("Inner", nil, junit("BeforeEach", "inner"), junit("Test", "x"))),
		}, "inner", ""},
		"a constructor": {"java", []*syntax.Draft{
			class("A", nil, st.Func("<init>", st.Name("made")), junit("BeforeEach", "hook"), junit("AfterEach", "end"), junit("Test", "x")),
		}, "made hook", "end"},
		"an instance not known": {"java", []*syntax.Draft{
			with(class("A", nil, st.Func("<init>", st.Name("made")), junit("BeforeEach", "hook"), junit("Test", "x")), on(st.Call(dotted("junit.TestInstance"), dotted("junit.PER_CLASS")))),
		}, "made hook", ""},
		"a sibling suite": {"rb", []*syntax.Draft{
			block("describe", texts("A"), hook("before", "other")), block("describe", texts("B"), block("it", texts("c"))),
		}, "", ""},
		"a provider that yields": {"py", []*syntax.Draft{yielding, st.Func("test_a")}, "open~", "open~"},
		"a provider that calls its parameter": {"py", []*syntax.Draft{
			unasked(st.Call(dotted("patch.setattr"), text("price"))), st.Func("test_a"),
		}, "patch", ""},
		"one that also yields": {"py", []*syntax.Draft{
			unasked(st.Call(dotted("patch.setattr"), text("price")), st.N(syntax.Yield)), st.Func("test_a"),
		}, "patch~", "patch~"},
		"a hook that calls its parameter": {"rb", []*syntax.Draft{
			with(st.Call(st.Name("around")), st.P(syntax.PartBlock, with(st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(st.Name("open"), st.Call(dotted("example.run"))))), takes("example")))),
			block("it", texts("a")),
		}, "open~", "open~"},
	} {
		tests, _ := run(t, c.surface, "test_a."+c.surface, c.items...)
		if len(tests) != 1 {
			t.Fatalf("%s: got %d tests", name, len(tests))
		}
		if unsure := strings.Contains(gaps(tests[0]), "share an instance"); unsure != strings.HasSuffix(name, "not known") {
			t.Errorf("%s: got gaps %q", name, gaps(tests[0]))
		}
		if before, after := order(tests[0].Before), order(tests[0].After); before != c.before || after != c.after {
			t.Errorf("%s: got before %q, after %q, gaps %q", name, before, after, gaps(tests[0]))
		}
	}
}

func TestInputs(t *testing.T) {
	t.Parallel()
	fixture := func(name string, args []string, options ...*syntax.Draft) *syntax.Draft {
		mark := dotted("pytest.fixture")
		if options != nil {
			mark = st.Call(mark, options...)
		}
		return with(st.Func(name), takes(args...), on(mark))
	}
	test := with(st.Func("test_a"), takes("db"))
	for name, c := range map[string]struct {
		others map[string][]*syntax.Draft
		items  []*syntax.Draft
		want   string // the providers' files from the test inward
		shared bool
		gap    bool
	}{
		"in the file":      {nil, []*syntax.Draft{fixture("db", nil), test}, "test_a.py", false, false},
		"shared":           {nil, []*syntax.Draft{fixture("db", nil, label("scope", text("module"))), test}, "test_a.py", true, false},
		"in a file around": {map[string][]*syntax.Draft{"conftest.py": {fixture("db", nil)}}, []*syntax.Draft{test}, "conftest.py", false, false},
		"extended": {map[string][]*syntax.Draft{"conftest.py": {fixture("db", nil)}},
			[]*syntax.Draft{fixture("db", []string{"db"}), test}, "test_a.py conftest.py", false, false},
		"under another name": {nil, []*syntax.Draft{fixture("make", nil, label("name", text("db"))), test}, "test_a.py", false, false},
		"not declared":       {nil, []*syntax.Draft{fixture("other", nil), test}, "", false, true},
		"many values":        {nil, []*syntax.Draft{fixture("db", nil, label("params", list(num("1")))), test}, "test_a.py", false, true},
		"each other":         {nil, []*syntax.Draft{fixture("db", []string{"b"}), fixture("b", []string{"db"}), test}, "test_a.py test_a.py", false, true},
	} {
		tests, _ := runWith(t, "py", "test_a.py", c.others, c.items...)
		if len(tests) != 1 || len(tests[0].Inputs) != 1 {
			t.Fatalf("%s: got %d tests", name, len(tests))
		}
		in := tests[0].Inputs[0]
		var files []string
		for at := []Input{in}; len(at) > 0; at = at[0].Inputs {
			if at[0].Provider.Valid() {
				files = append(files, at[0].Provider.Tree().Path())
			}
		}
		if got := strings.Join(files, " "); got != c.want || in.Shared != c.shared || (len(tests[0].Gaps) > 0) != c.gap {
			t.Errorf("%s: got %q, shared %v, gaps %q", name, got, in.Shared, gaps(tests[0]))
		}
	}
}

func TestLazyNames(t *testing.T) {
	t.Parallel()
	tests, _ := run(t, "rb", "a.rb", block("describe", texts("A"),
		block("let", texts("x"), num("1")), block("let!", texts("y"), num("1")),
		block("describe", texts("B"), block("let", texts("x"), num("2")), block("it", texts("c")))))
	got := map[string]Input{}
	for _, in := range tests[0].Inputs {
		got[in.Name] = in
	}
	if len(got) != 2 || got["x"].Eager || !got["y"].Eager || got["x"].Target.Span().Line < got["y"].Target.Span().Line {
		t.Errorf("got %+v", tests[0].Inputs)
	}
}

func TestRows(t *testing.T) {
	t.Parallel()
	mark := func(names *syntax.Draft, values ...*syntax.Draft) *syntax.Draft {
		return st.Call(dotted("pytest.mark.parametrize"), names, list(values...))
	}
	test := func(marks ...*syntax.Draft) *syntax.Draft {
		return with(st.Func("test_a"), takes("a", "b"), on(marks...))
	}
	pair := list(num("1"), num("2"))
	param := func(options ...*syntax.Draft) *syntax.Draft {
		return st.Call(dotted("pytest.param"), append([]*syntax.Draft{num("1"), num("2")}, options...)...)
	}
	for name, c := range map[string]struct {
		items []*syntax.Draft
		rows  int
		cells string
		gap   bool
	}{
		"by names":         {[]*syntax.Draft{test(mark(text("b, a"), pair, pair))}, 2, "b=1 a=2", false},
		"one name":         {[]*syntax.Draft{test(mark(text("a"), num("1")), mark(text("b"), num("2"), num("3")))}, 2, "a=1 b=2", false},
		"packed":           {[]*syntax.Draft{test(mark(list(text("a"), text("b")), param()))}, 1, "a=1 b=2", false},
		"packed with mark": {[]*syntax.Draft{test(mark(text("a,b"), param(label("marks", dotted("pytest.mark.skip")))))}, 0, "", true},
		"not a name":       {[]*syntax.Draft{test(mark(text("c"), num("1")))}, 0, "", true},
		"too many":         {[]*syntax.Draft{test(mark(text("a"), num("1")), mark(text("b,a"), list(num("1"), num("2"), num("3"))))}, 0, "", true},
		"not written out":  {[]*syntax.Draft{test(st.Call(dotted("pytest.mark.parametrize"), text("a,b"), dotted("plugin.cases")))}, 0, "", true},
		"from the file":    {[]*syntax.Draft{st.Let("pytestmark", mark(text("a,b"), pair)), test()}, 1, "a=1 b=2", false},
	} {
		tests, _ := run(t, "py", "test_a.py", c.items...)
		if len(tests) != 1 {
			t.Fatalf("%s: got %d tests", name, len(tests))
		}
		var cells []string
		if len(tests[0].Rows) > 0 {
			for _, cell := range tests[0].Rows[0].Cells {
				cells = append(cells, parameterName(cell.Target)+"="+cell.Value.Literal().Value)
			}
		}
		if got := strings.Join(cells, " "); len(tests[0].Rows) != c.rows || got != c.cells || (len(tests[0].Gaps) > 0) != c.gap {
			t.Errorf("%s: got %d rows, first %q, gaps %q", name, len(tests[0].Rows), got, gaps(tests[0]))
		}
	}
}

func TestLoopRows(t *testing.T) {
	t.Parallel()
	each := func(over *syntax.Draft) *syntax.Draft {
		return block("describe", texts("A"), st.N(syntax.Loop, st.A(syntax.AttrForm, "each"), st.P(syntax.PartTarget, st.Name("n")), st.P(syntax.PartOver, over),
			st.P(syntax.PartBody, st.Block(block("it", texts("a"))))))
	}
	tests, _ := run(t, "rb", "a.rb", each(list(num("1"), num("2"))))
	if len(tests) != 1 || len(tests[0].Rows) != 2 || len(tests[0].Gaps) != 0 {
		t.Errorf("got %+v", tests)
	}
	tests, _ = run(t, "rb", "a.rb", each(st.Name("other")))
	if len(tests) != 1 || len(tests[0].Rows) != 0 || len(tests[0].Gaps) != 1 {
		t.Errorf("got %+v", tests)
	}
}
