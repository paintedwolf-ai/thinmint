package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// calling gives a meaning to the calls about what a double received. The first
// argument is the double, a number is how many calls there are, and the rest is
// what they are called with. A text is the message. The name any stands for every value.
var calling = map[string]frameworks.CheckRow{
	"got":     {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Interaction}, Failure: "throw"},
	"atleast": {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Interaction}, Failure: "throw"},
	"lost":    {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Interaction}, Failure: "throw"},
	"awaits":  {Effect: "check", Meaning: frameworks.Meaning{Kind: frameworks.Interaction}, Failure: "record", Evaluated: "verified"},
	"verify":  {Effect: "verify", Failure: "record"},
	"record":  {Effect: "step", Chaining: frameworks.Chaining{Returns: "record"}},
}

func readCalling(call syntax.Node, name string) (checks.Expression, bool) {
	row, ok := calling[name]
	if !ok {
		return checks.Expression{}, false
	}
	s := checks.Step{At: call, Row: &row, Kind: row.Kind, Negated: name == "lost"}
	for i, a := range call.All(syntax.PartArguments) {
		v := a.One(syntax.PartValue)
		o := checks.Operand{Role: frameworks.AsArguments, Node: v}
		switch {
		case i == 0:
			s.Subject.Node = v
			continue
		case v.Kind() == syntax.Literal && v.Literal().Form == "number":
			o.Role = frameworks.AsCount
			if name == "atleast" {
				o.Row.Counts = "least"
			}
		case v.Kind() == syntax.Literal && v.Literal().Form == "text":
			o.Role = frameworks.AsMessage
		case v.Kind() == syntax.Name && v.Name() == "any":
			o.Matcher = &checks.Expression{Steps: []checks.Step{{At: v, Row: &frameworks.CheckRow{Effect: "wildcard"}}}}
		case v.Kind() == syntax.Name && v.Name() == "strict":
			o.Row.Others = "fail"
		}
		s.Operands = append(s.Operands, o)
	}
	return checks.Expression{Steps: []checks.Step{s}, Value: checks.Returned{Is: row.Returns}}, true
}

// checked lists the checks of a test in order, with a star for each argument that
// accepts everything, and a question mark if more may be checked.
func checked(w *walker) string {
	names := map[int]string{}
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if n.Kind() == syntax.Name {
			names[n.Span().Start] = n.Name()
		}
		for _, c := range n.Children() {
			visit(c)
		}
	}
	source := w.meanings
	for noted, ok := source.(relying); ok; noted, ok = source.(relying) {
		source = noted.meanings
	}
	visit(source.(written).file)
	var out []string
	for _, c := range w.test.Checks {
		s := strings.TrimSpace(c.Kind + " " + c.Variant)
		for _, o := range c.Operands[1:] {
			if o.Wildcard {
				s += " *"
			} else {
				s += " " + names[o.Span.Start]
			}
		}
		out = append(out, s)
	}
	s := strings.Join(out, ", ")
	for _, u := range w.test.Unknowns {
		if u.MayCheck {
			return strings.TrimSpace(s + " ?")
		}
	}
	return s
}

func TestWhatADoubleReceived(t *testing.T) {
	word := func(name string, more ...draft) draft {
		return st.Call(st.Name(name), append(drafts{st.Name("m")}, more...)...)
	}
	for name, c := range map[string]struct {
		want string
		body func() []draft
	}{
		"called":           {"interaction", func() []draft { return drafts{word("got")} }},
		"called with":      {"interaction * a", func() []draft { return drafts{word("got", st.Name("any"), st.Name("a"))} }},
		"called twice":     {"interaction", func() []draft { return drafts{word("got", number(2))} }},
		"not called with":  {"interaction negated a", func() []draft { return drafts{word("lost", st.Name("a"))} }},
		"at least once":    {"interaction", func() []draft { return drafts{word("atleast", number(1))} }},
		"any number":       {"condition", func() []draft { return drafts{word("atleast", number(0))} }},
		"others fail":      {"condition strict ?", func() []draft { return drafts{word("got", st.Name("strict"))} }},
		"expected":         {"?", func() []draft { return drafts{word("awaits", st.Name("a"))} }},
		"expected and met": {"interaction a", func() []draft { return drafts{word("awaits", st.Name("a")), word("verify")} }},
		"two expected": {"interaction a, interaction *", func() []draft {
			return drafts{word("awaits", st.Name("a")), word("awaits", st.Name("any")), word("verify")}
		}},
		"of another double": {"condition ?", func() []draft { return drafts{word("awaits", st.Name("a")), on("verify", "other")} }},
		"verified before":   {"condition ?", func() []draft { return drafts{word("verify"), word("awaits", st.Name("a"))} }},
		"verified on one path": {"interaction a ?", func() []draft {
			return drafts{word("awaits", st.Name("a")), given(st.Name("c"), word("verify"))}
		}},
		"expected on one path": {"condition a", func() []draft {
			return drafts{given(st.Name("c"), word("awaits", st.Name("a"))), word("verify")}
		}},
	} {
		for _, surface := range []string{"py", "js"} {
			if got := checked(lowered(t, surface, st.Func("test", c.body()...))); got != c.want {
				t.Errorf("%s on %s: got %q, want %q", name, surface, got, c.want)
			}
		}
	}
}

// TestRecordOfADouble compares what a double recorded before and after a call.
func TestRecordOfADouble(t *testing.T) {
	record := func() draft { return on("record", "m") }
	for _, surface := range []string{"py", "js"} {
		w := lowered(t, surface, st.Func("test", on("act", "m"), st.Call(st.Name("equal"), record(), record())))
		c := w.test.Checks[0]
		if len(c.Operands) != 2 || c.Operands[0] == c.Operands[1] {
			t.Fatalf("%s: two reads of a record are one value", surface)
		}
		for _, read := range c.Operands {
			if len(read.Deps) != 1 || !read.Deps[0].Unknown || read.Deps[0].Origin != nil {
				t.Errorf("%s: passing the double to act leaves its history open", surface)
			}
		}
		w = lowered(t, surface, st.Func("test", on("act", "other"), st.Call(st.Name("equal"), record(), st.Name("a"))))
		if n := len(w.test.Checks[0].Operands[0].Deps); n != 0 {
			t.Errorf("%s: a record depends on %d calls that never had the double", surface, n)
		}
	}
}

func TestMessageOfACheck(t *testing.T) {
	for _, surface := range []string{"py", "js"} {
		w := lowered(t, surface, st.Func("test", st.Call(st.Name("got"), st.Name("m"), text("why")), on("got", "m", "a")))
		said, silent := w.test.Checks[0], w.test.Checks[1]
		if said.Message == nil || strings.TrimSpace(said.Message.Raw) != `"why"` || len(said.Operands) != 1 {
			t.Errorf("%s: the message is %v, beside %d operands", surface, said.Message, len(said.Operands))
		}
		if silent.Message != nil {
			t.Errorf("%s: an argument is no message", surface)
		}
	}
}

// assertionMessagePaths uses calls with a real message operand, unlike the
// bare operand pair in the general check-row probe.
func assertionMessagePaths(t *testing.T) {
	for _, pass := range []bool{true, false} {
		b, py := "false", "False"
		if pass {
			b, py = "true", "True"
		}
		check := func(test *graph.Test, lazy bool) {
			t.Helper()
			if len(test.Paths) != 1 || len(test.Checks) == 0 || test.Checks[0].Message == nil {
				t.Fatalf("%s: %d paths, checks %v", test.Lang, len(test.Paths), test.Checks)
			}
			p := test.Paths[0]
			var names []string
			for _, op := range p.Operations {
				names = append(names, op.Name)
			}
			want := []string{"msg"}
			if lazy && pass {
				want = nil
			}
			if pass {
				want = append(want, "after")
			}
			if !slices.Equal(names, want) || p.IsSuccessful() != pass || len(p.Checks) == 0 || p.Checks[0] != test.Checks[0] {
				t.Errorf("%s pass=%t: operations %v, success=%t, checks %v", test.Lang, pass, names, p.IsSuccessful(), p.Checks)
			}
		}
		check(testOf(t, "py", "assert "+py+", msg()\nassert after()", "def msg(): return 'why'\ndef after(): return True"), true)
		check(rustLibraryTest(t, "fn msg()->i32{1} fn after()->bool{true}\n#[test] fn note(){assert!("+b+",\"{}\",msg());assert!(after());}", "", ""), true)
		check(testOf(t, "go", "require.True(t,"+b+",msg())\nrequire.True(t,after())", "import \"github.com/stretchr/testify/require\"\nfunc msg() string{return \"why\"}\nfunc after() bool{return true}"), false)
		for _, ext := range []string{"js", "ts", "tsx"} {
			path := "note.test." + ext
			src := "import {test} from 'vitest';import assert from 'node:assert';\nfunction msg(){return 'why'} function after(){return true}\ntest('note',()=>{assert.ok(" + b + ",msg());assert.ok(after());});"
			check(lowerFiles(t, map[string]string{path: src}, path), false)
		}
	}
}

// A message can supersede the assertion failure. In particular, the
// handler must see the message's writes without changing the normal path.
func TestMessageTransfer(t *testing.T) {
	const helper = "def boom():\n    raise ValueError()"
	for _, tc := range []struct {
		message, exception string
		fromCheck          bool
	}{
		{"(state := 1)", "AssertionError", true},
		{"boom()", "ValueError", false},
	} {
		expected := "0"
		if tc.fromCheck {
			expected = "1"
		}
		g := testOf(t, "py", "flag = input()\nstate = 0\ntry:\n    assert flag, "+tc.message+"\nexcept "+tc.exception+":\n    assert state == "+expected+"\n    return\nassert state == 0", helper)
		var passed, caught bool
		for _, p := range g.Paths {
			if !p.IsSuccessful() || len(p.Checks) != 2 {
				t.Fatalf("%s: checks %v exits %v", tc.message, p.Checks, p.Exits)
			}
			if len(p.Exits) == 0 {
				passed = true
				if len(p.Operations) != 1 || p.Operations[0].Name != "input" {
					t.Errorf("effects on success: %v", p.Operations)
				}
				continue
			}
			e := p.Exits[0]
			if e.Kind != byThrow || !e.Caught || e.Handler == nil || (e.Check != nil) != tc.fromCheck || e.Check != nil && e.Check != p.Checks[0] {
				t.Fatalf("%s: unexpected exit %+v", tc.message, e)
			}
			caught = true
		}
		if !passed || !caught {
			t.Errorf("%s: normal=%t caught=%t", tc.message, passed, caught)
		}
	}
}

func TestMessageEvaluationOrder(t *testing.T) {
	const root = `fn note()->i32{1}
fn second()->i32{2}
fn stop()->i32{panic!()}
#[test] fn test_value(){`
	for _, tc := range []struct {
		call   string
		ops    []string
		origin bool
	}{
		{`assert_eq!(1, 1, "{x}", x=note())`, nil, false},
		{`assert_eq!(1, 2, "{} {x}", note(), x=second())`, []string{"note", "second"}, true},
		{`assert_eq!(1, 2, "{y} {x}", x=note(), y=second())`, []string{"note", "second"}, true},
		{`assert_eq!(1, 2, "{} {x}", stop(), x=second())`, []string{"stop"}, false},
	} {
		g := rustLibraryTest(t, root+tc.call+";}", "", "")
		if len(g.Paths) != 1 || len(g.Paths[0].Checks) != 1 {
			t.Fatalf("%s: paths %v", tc.call, g.Paths)
		}
		p := g.Paths[0]
		c := p.Checks[0]
		var names []string
		for _, o := range p.Operations {
			names = append(names, o.Name)
		}
		if c.Kind != "equal" || len(c.Operands) != 2 || c.Message == nil || !slices.Equal(names, tc.ops) {
			t.Fatalf("%s: %v %v", tc.call, c, names)
		}
		if len(tc.ops) == 0 {
			if !p.IsSuccessful() {
				t.Fatal("unused format argument interrupted success")
			}
		} else if len(p.Exits) != 1 || (p.Exits[0].Check == c) != tc.origin {
			t.Errorf("%s: wrong exit %v", tc.call, p.Exits)
		}
	}
	const defs = "def skipped(): return True\ndef note(): return 'why'"
	g := testOf(t, "py", "assert False and skipped(), note()", defs)
	if len(g.Paths) != 1 || len(g.Paths[0].Operations) != 1 || g.Paths[0].Operations[0].Name != "note" || len(g.Paths[0].Exits) != 1 || g.Paths[0].Exits[0].Check == nil {
		t.Errorf("short circuit: %v", g.Paths)
	}
}

func TestMessageDoesNotSettleCondition(t *testing.T) {
	for _, cond := range []string{"price() == 1", "1 == 1"} {
		for _, message := range []string{"'fixed'", "f'got {price()}'"} {
			g := lowerFiles(t, map[string]string{
				"prod.py":       "def price(): return 1",
				"test_price.py": "from prod import price\ndef test_price():\n    try:\n        assert " + cond + ", " + message + "\n    except AssertionError:\n        pass\n",
			}, "test_price.py")
			if len(g.Checks) != 1 || g.Checks[0].Message == nil {
				t.Fatalf("%s: missing assertion evidence", message)
			}
			varies := cond == "price() == 1"
			if varies && !operationNamed(t, g, "price").Production {
				t.Fatal("test must call production")
			}
			var normal, caught bool
			for _, p := range g.Paths {
				var handled bool
				for _, e := range p.Exits {
					if e.Check == g.Checks[0] && e.Caught {
						handled = true
					}
				}
				if handled {
					caught = true
				} else if len(p.Exits) == 0 {
					normal = true
				}
				calls := 0
				if varies {
					calls++
				}
				if handled && message != "'fixed'" {
					calls++
				}
				if len(p.Operations) != calls {
					t.Errorf("%s, %s: caught=%t operations %v, want %d", cond, message, handled, p.Operations, calls)
				}
			}
			if !normal || caught != varies {
				t.Errorf("%s, %s: normal=%t caught=%t", cond, message, normal, caught)
			}
		}
	}
}
