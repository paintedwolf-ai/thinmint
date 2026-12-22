package checks

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// ambient resolves a bare name as one that a runner supplies.
type ambient struct{ fake }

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

func collection(items ...draft) draft {
	entries := make([]draft, len(items))
	for i, item := range items {
		entries[i] = st.N(syntax.Entry, st.P(syntax.PartValue, item))
	}
	return st.N(syntax.Collection, st.A(syntax.AttrForm, "list"), st.P(syntax.PartEntries, entries...))
}

func withBlock(call draft) draft {
	st.P(syntax.PartBlock, st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(st.Name("f")))))(call)
	return call
}

// TestRubyRows reads RSpec and Minitest by the rows that come with thinmint.
func TestRubyRows(t *testing.T) {
	t.Parallel()
	set := frameworks.Builtin()
	known := func(n syntax.Node) (Held, bool) {
		return Held{Identity: resolve.Identity{Outcome: resolve.External, Module: "Minitest::Test"}}, n.Name() == "self"
	}
	x := func() draft { return st.Name("x") }
	to := func(m draft) draft { return then(bare("expect", x()), "to", m) }
	not := func(m draft) draft { return then(bare("expect", x()), "not_to", m) }
	for name, c := range map[string]struct {
		source draft
		want   string
	}{
		"eq":                          {to(bare("eq", num("3"))), "equal(x expected:3)"},
		"not eq":                      {not(bare("eq", num("3"))), "not_equal(x expected:3)"},
		"the same in Minitest":        {on("self.assert_equal", num("3"), x()), "equal(x expected:3)"},
		"any order":                   {to(bare("contain_exactly", num("3"), num("4"))), "equal ignores_order(x item:3 item:4)"},
		"one item is no value":        {to(bare("contain_exactly", num("3"))), "equal ignores_order(x item:3)"},
		"item by a matcher":           {to(bare("contain_exactly", bare("be_nil"))), "equal ignores_order(x item:{absent(-)})"},
		"excludes one":                {not(bare("include", num("3"))), "excludes(x item:3)"},
		"several items":               {not(bare("include", num("3"), num("4"))), "excludes(x item:3 item:4)"},
		"all of several":              {to(bare("include", num("3"), num("4"))), "contains(x item:3 item:4)"},
		"two matchers joined":         {to(bare("include", then(bare("start_with", text("a")), "and", bare("end_with", text("b"))))), "contains(x)?"},
		"matcher in a list":           {to(bare("include", collection(num("3"), bare("be_nil")))), "contains(x)?"},
		"matcher in a list in a list": {to(bare("include", collection(collection(bare("be_nil"))))), "contains(x)?"},
		"list of values":              {to(bare("include", collection(num("3"), num("4")))), "contains(x item:collection)"},
		"value with a link":           {to(bare("include", then(text("a"), "upcase"))), "contains(x item:call) assumed"},
		"name of nothing known":       {to(bare("include", st.Name("a"))), "contains(x item:a) assumed"},
		"stricter than eq":            {to(bare("eql", num("3"))), "equal same_type(x expected:3)"},
		"pattern":                     {to(bare("match", st.Lit("pattern", "a+"))), "pattern(x expected:a+)"},
		"text as a pattern":           {to(bare("match", text("a+"))), "(x matcher:{?})"},
		"failure with a message":      {then(withBlock(bare("expect")), "to", bare("raise_error", text("no"))), "equalmust_fail(lambda failure:::Exception expected:no)"},
		"no failure with a message":   {then(withBlock(bare("expect")), "not_to", bare("raise_error", text("no"))), "not equalmust_fail(lambda failure:::Exception expected:no)"},
		"class and pattern":           {then(withBlock(bare("expect")), "to", bare("raise_error", st.Name("E"), st.Lit("pattern", "n"))), "patternmust_fail(lambda failure:E expected:n)"},
		"class or message":            {then(withBlock(bare("expect")), "to", bare("raise_error", st.Name("e"))), "must_fail(lambda)?"},
		"text looked for":             {on("self.assert_match", text("a+"), x()), "contains(x expected:a+)"},
		"pattern looked for":          {on("self.refute_match", st.Lit("pattern", "a+"), x()), "not pattern(x expected:a+)"},
		"text or pattern":             {on("self.assert_match", st.Name("p"), x()), "(x expected:p)?"},
		"operator":                    {to(binary("gt", bare("be"), num("3"))), "gt(x bound:3)"},
		"be alone":                    {to(bare("be")), "truthy(x)"},
		"be with a value":             {to(bare("be", num("3"))), "identity(x expected:3)"},
		"close":                       {to(then(bare("be_within", num("1")), "of", num("3"))), "equal close(x expected:3 tolerance:1)"},
		"another measure":             {to(then(bare("be_within", num("1")), "percent_of", num("3"))), "(x)?"},
		"range":                       {to(bare("be_between", num("1"), num("3"))), "within(x bound:1 bound:3)"},
		"block":                       {then(withBlock(bare("expect")), "to", bare("raise_error", st.Name("::StandardError"))), "must_fail(lambda failure:::StandardError)"},
		"must not fail":               {then(withBlock(bare("expect")), "not_to", bare("raise_error")), "not must_fail(lambda failure:::Exception)"},
		"matcher of the project":      {to(bare("be_shiny")), "(x)?"},
		"outside a delta":             {on("self.refute_in_delta", num("3"), x()), "not equal close(x expected:3 tolerance:0.001)"},
		"operator as an argument":     {on("self.assert_operator", x(), st.Lit("symbol", "<"), num("3")), "predicate(x operator:< expected:3)"},
		"predicate as an argument":    {on("self.assert_operator", x(), st.Lit("symbol", "ok?")), "predicate(x predicate:ok?)"},
	} {
		tree := st.File(t, st.Surface(t, "rb"), "x", c.source)
		r := &reader{names: ambient{}, set: set, surface: "rb", runners: []string{"rspec"}, known: known}
		if got := said(r.read(tree.Root().One(syntax.PartItems), set.Row)); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}

// TestSharedNames reads a name that RSpec and Minitest both supply.
func TestSharedNames(t *testing.T) {
	t.Parallel()
	set := frameworks.Builtin()
	raises := withBlock(bare("_"))
	for name, c := range map[string]struct {
		source  draft
		runners []string
		want    string
	}{
		"in Minitest":      {then(bare("expect", st.Name("x")), "must_equal", num("3")), []string{"minitest"}, "equal(x expected:3)"},
		"wrong in RSpec":   {then(bare("expect", st.Name("x")), "must_equal", num("3")), []string{"rspec"}, "?"},
		"runner not known": {then(bare("expect", st.Name("x")), "must_equal", num("3")), nil, "nothing"},
		"operator":         {then(bare("_", st.Name("x")), "wont_be", st.Lit("symbol", "<"), num("3")), []string{"minitest"}, "not predicate(x operator:< expected:3)"},
		"block":            {then(raises, "must_raise", st.Name("E")), []string{"minitest"}, "must_fail(lambda failure:E)"},
	} {
		tree := st.File(t, st.Surface(t, "rb"), "x", c.source)
		r := &reader{names: ambient{}, set: set, surface: "rb", runners: c.runners, known: func(syntax.Node) (Held, bool) { return Held{}, false }}
		if got := said(r.read(tree.Root().One(syntax.PartItems), set.Row)); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}
