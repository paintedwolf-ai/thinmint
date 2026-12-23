package lower

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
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
		act := w.test.Operations[0]
		if of := c.Operands[0]; len(of.Deps) != 2 || of.Deps[0] != of.Receiver || of.Deps[1] != act.Results[0] {
			t.Errorf("%s: a record must depend on the double and on the call that was given it", surface)
		}
		w = lowered(t, surface, st.Func("test", on("act", "other"), st.Call(st.Name("equal"), record(), st.Name("a"))))
		if n := len(w.test.Checks[0].Operands[0].Deps); n != 1 {
			t.Errorf("%s: a record depends on %d calls that never had the double", surface, n-1)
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
