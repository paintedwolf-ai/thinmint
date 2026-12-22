package checks

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// ambient resolves a bare name as one that a runner supplies.
type ambient struct{ written }

func (ambient) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Call {
		n = n.One(syntax.PartCallee)
	}
	if n.Kind() != syntax.Name {
		return resolve.Identity{}
	}
	return resolve.Identity{Outcome: resolve.External, Members: []string{n.Name()}}
}

func bare(name string, arguments ...draft) draft { return st.Call(st.Name(name), arguments...) }

func binary(op string, left, right draft) draft {
	return st.N(syntax.OperatorNode, st.A(syntax.AttrOps, op), st.P(syntax.PartOperands, left, right))
}

func withBlock(call draft) draft {
	st.P(syntax.PartBlock, st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(st.Name("f")))))(call)
	return call
}

// TestRubyRows reads RSpec and Minitest by the rows that come with thinmint.
func TestRubyRows(t *testing.T) {
	t.Parallel()
	set := frameworks.Builtin()
	known := func(n syntax.Node) (resolve.Identity, bool) {
		return resolve.Identity{Outcome: resolve.External, Module: "Minitest", Members: []string{"Test"}}, n.Name() == "self"
	}
	x := func() draft { return st.Name("x") }
	to := func(m draft) draft { return then(bare("expect", x()), "to", m) }
	not := func(m draft) draft { return then(bare("expect", x()), "not_to", m) }
	for name, c := range map[string]struct {
		source draft
		want   string
	}{
		"eq":                       {to(bare("eq", num("3"))), "equal(x expected:3)"},
		"not eq":                   {not(bare("eq", num("3"))), "not_equal(x expected:3)"},
		"the same in Minitest":     {on("self.assert_equal", num("3"), x()), "equal(x expected:3)"},
		"any order":                {to(bare("contain_exactly", num("3"), num("4"))), "equal ignores_order(x item:3 item:4)"},
		"one item is no value":     {to(bare("contain_exactly", num("3"))), "equal ignores_order(x item:3)"},
		"item by a matcher":        {to(bare("contain_exactly", bare("be_nil"))), "equal ignores_order(x item:{absent(-)})"},
		"excludes one":             {not(bare("include", num("3"))), "excludes(x expected:3)"},
		"several items":            {not(bare("include", num("3"), num("4"))), "not (x matcher:{?})"},
		"operator":                 {to(binary("gt", bare("be"), num("3"))), "gt(x bound:3)"},
		"be alone":                 {to(bare("be")), "truthy(x)"},
		"be with a value":          {to(bare("be", num("3"))), "identity(x expected:3)"},
		"close":                    {to(then(bare("be_within", num("1")), "of", num("3"))), "equal close(x expected:3 tolerance:1)"},
		"another measure":          {to(then(bare("be_within", num("1")), "percent_of", num("3"))), "(x)?"},
		"range":                    {to(bare("be_between", num("1"), num("3"))), "within(x bound:1 bound:3)"},
		"block":                    {then(withBlock(bare("expect")), "to", bare("raise_error", st.Name("E"))), "must_fail(lambda failure:E)"},
		"must not fail":            {then(withBlock(bare("expect")), "not_to", bare("raise_error")), "not must_fail(lambda failure:::Exception)"},
		"matcher of the project":   {to(bare("be_shiny")), "(x)?"},
		"outside a delta":          {on("self.refute_in_delta", num("3"), x()), "not equal close(x expected:3 tolerance:0.001)"},
		"operator as an argument":  {on("self.assert_operator", x(), st.Lit("symbol", "<"), num("3")), "predicate(x operator:< expected:3)"},
		"predicate as an argument": {on("self.assert_operator", x(), st.Lit("symbol", "ok?")), "predicate(x predicate:ok?)"},
	} {
		tree := st.File(t, st.Surface(t, "rb"), "x", c.source)
		r := &reader{names: ambient{}, set: set, surface: "rb", known: known}
		if got := said(r.read(tree.Root().One(syntax.PartItems), set.Row)); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}
