package lower

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// doubling gives a meaning to the calls about doubles. The first argument of
// those that replace something is its name, the last is what stands there or
// what it gives.
var doubling = map[string]frameworks.CheckRow{
	"put":     {Effect: "double", Doubling: frameworks.Doubling{During: "test", Sets: "binding", Original: "not_called"}},
	"answer":  {Effect: "double", Doubling: frameworks.Doubling{During: "test", Sets: "value", Original: "not_called"}},
	"run":     {Effect: "double", Doubling: frameworks.Doubling{During: "test", Sets: "implementation", Original: "not_called"}},
	"breaks":  {Effect: "double", Doubling: frameworks.Doubling{During: "test", Sets: "failure", Original: "not_called"}},
	"watch":   {Effect: "double", Doubling: frameworks.Doubling{During: "test", Original: "called"}},
	"prepare": {Effect: "double", Doubling: frameworks.Doubling{During: "block", Sets: "value", Original: "not_called"}},
	"begin":   {Effect: "double", Doubling: frameworks.Doubling{During: "open"}},
	"back":    {Effect: "double", Doubling: frameworks.Doubling{Ends: "this"}},
	"allback": {Effect: "double", Doubling: frameworks.Doubling{Ends: "all"}},
}

func readDouble(call syntax.Node, name string) (checks.Expression, bool) {
	row, ok := doubling[name]
	if !ok {
		return checks.Expression{}, false
	}
	s := checks.Step{At: call, Row: &row}
	var values []syntax.Node
	for _, a := range call.All(syntax.PartArguments) {
		values = append(values, a.One(syntax.PartValue))
	}
	if len(values) > 0 {
		s.Replaces = checks.Replaced{Path: values[0]}
		row.Replaces = &frameworks.Target{}
	}
	if len(values) > 1 {
		s.Operands = []checks.Operand{{Role: frameworks.AsResult, Node: values[1]}}
	}
	return checks.Expression{Steps: []checks.Step{s}, Value: checks.Returned{Is: "result"}}, true
}

// answers says what became of each call of price, in order of the source: a
// double answered it, may have, or did not.
func answers(w *walker) string {
	var out []string
	for _, op := range w.test.Operations {
		if op.Name != "price" && !strings.HasSuffix(op.Name, ".price") {
			continue
		}
		is := ""
		if strings.HasSuffix(op.StableTarget, "#price/0") {
			is = "original"
		}
		for _, by := range w.test.Operations {
			switch r := by.Replacement; {
			case r == nil:
			case slices.Contains(r.Possible, op):
				is = "unknown"
			case slices.Contains(r.Answered, op):
				is = "double"
			}
		}
		if is == "" && op.Unknown {
			is = "unknown"
		}
		if is != "" && (!slices.Contains(out, is) || is != "unknown") {
			out = append(out, is)
		}
	}
	return strings.Join(out, " ")
}

func text(s string) draft { return st.Lit("text", s) }
func number(n int) draft  { return st.Lit("number", strconv.Itoa(n)) }
func price() draft        { return st.Call(st.Name("check"), st.Call(st.Name("price"))) }
func onto(object, member string) draft {
	return st.Call(st.Dot(st.Name(object), member))
}

func expectAnswers(t *testing.T, want string, body func() []draft) {
	t.Helper()
	for _, surface := range []string{"py", "js"} {
		w := lowered(t, surface, st.Func("test", body()...), st.Func("price", returnsValue(number(1))), st.Func("tax", returnsValue(number(2))),
			st.Func("inner", st.Call(st.Name("price"))))
		if got := answers(w); got != want {
			t.Errorf("%s: got %q, want %q", surface, got, want)
		}
	}
}

func returnsValue(v draft) draft {
	return st.N(syntax.Exit, st.A(syntax.AttrForm, byReturn), st.P(syntax.PartValue, v))
}

func TestWhatADoubleAnswers(t *testing.T) {
	replaced := func(row string, by ...func() draft) func() []draft {
		return func() []draft {
			arguments := []draft{text("price")}
			for _, b := range by {
				arguments = append(arguments, b())
			}
			return drafts{st.Call(st.Name(row), arguments...), price()}
		}
	}
	ten := func() draft { return number(10) }
	named := func(n string) func() draft { return func() draft { return st.Name(n) } }
	expectAnswers(t, "original", func() []draft { return drafts{price()} })
	expectAnswers(t, "double", replaced("answer", ten))
	expectAnswers(t, "double", replaced("put", named("tax")))
	expectAnswers(t, "unknown", replaced("put", named("elsewhere")))
	expectAnswers(t, "double", replaced("breaks", ten))
	// The double of another function answers nothing here.
	expectAnswers(t, "original", func() []draft { return drafts{st.Call(st.Name("answer"), text("tax"), number(10)), price()} })
	// A double can run the original itself.
	expectAnswers(t, "double", replaced("run", named("tax")))
	expectAnswers(t, "unknown", replaced("run", named("elsewhere")))
	expectAnswers(t, "original", replaced("run", named("price")))
	expectAnswers(t, "original", replaced("watch"))
	// One that does not say what it replaces may answer any call after it.
	expectAnswers(t, "unknown", func() []draft { return drafts{on("begin"), price()} })
	expectAnswers(t, "original unknown", func() []draft { return drafts{price(), on("begin"), price()} })
}

func TestHowLongADoubleStands(t *testing.T) {
	put := func() draft { return st.Let("d", st.Call(st.Name("answer"), text("price"), number(10))) }
	hold := func() draft { return st.Let("d", st.Call(st.Name("prepare"), text("price"), number(10))) }
	// Before it is made, and after it has ended, the original answers.
	expectAnswers(t, "original double", func() []draft { return drafts{price(), put(), price()} })
	expectAnswers(t, "double original", func() []draft { return drafts{put(), price(), onto("d", "back"), price()} })
	expectAnswers(t, "double original", func() []draft { return drafts{put(), price(), on("allback"), price()} })
	// One that is prepared stands from where it is begun.
	expectAnswers(t, "original double original", func() []draft {
		return drafts{hold(), price(), onto("d", "begin"), price(), onto("d", "back"), price()}
	})
	// On one path only it is not known at the call after both.
	expectAnswers(t, "unknown", func() []draft { return drafts{put(), given(st.Name("c"), onto("d", "back")), price()} })
	expectAnswers(t, "unknown", func() []draft { return drafts{put(), on("other", "d"), price()} })
	expectAnswers(t, "double", func() []draft { return drafts{put(), on("other", "c"), price()} })
}

func TestFailureOfADouble(t *testing.T) {
	throws := func(row string) func() []draft {
		return func() []draft {
			return drafts{st.Func("test", st.Call(st.Name(row), text("price"), st.Name("v")), st.Call(st.Name("price")), on("check", "b")),
				st.Func("price", returnsValue(number(1)))}
		}
	}
	expect(t, throws("breaks"), "throw")
	expect(t, throws("answer"), "truthy b")
}
