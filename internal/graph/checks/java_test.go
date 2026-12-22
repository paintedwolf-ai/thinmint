package checks

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// static resolves a bare name as one that a static import of a class gives.
type static struct {
	fake
	from []string
}

func (w static) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Call {
		n = n.One(syntax.PartCallee)
	}
	if n.Kind() != syntax.Name {
		return resolve.Identity{}
	}
	set := frameworks.Builtin()
	for _, module := range w.from {
		id := resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{n.Name()}}
		_, check := set.Row("java", id)
		_, matcher := set.Matcher("java", "hamcrest", id)
		if check || matcher || n.Name() == "either" && module == "org.hamcrest.Matchers" {
			return id
		}
	}
	return resolve.Identity{}
}

// reference is x::name, the method itself.
func reference(object draft, name string) draft {
	out := st.Dot(object, name)
	st.F(syntax.IsCallable)(out)
	return out
}

func lambda(result draft) draft {
	return st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block(result)))
}

// TestJavaRows reads JUnit and Hamcrest by the rows that come with thinmint.
func TestJavaRows(t *testing.T) {
	t.Parallel()
	five, four := []string{"org.junit.jupiter.api.Assertions"}, []string{"org.junit.Assert", "org.hamcrest.Matchers"}
	x := func() draft { return st.Name("x") }
	that := func(m draft) draft { return bare("assertThat", x(), m) }
	for name, c := range map[string]struct {
		from   []string
		source draft
		want   string
	}{
		"equal in 5":            {five, bare("assertEquals", num("3"), x()), "equal method(x expected:3)"},
		"equal in 4":            {four, bare("assertEquals", num("3"), x()), "equal method(x expected:3)"},
		"message in 5":          {five, bare("assertEquals", num("3"), x(), text("m")), "equal method(x expected:3 message:m)"},
		"message in 4":          {four, bare("assertEquals", text("m"), num("3"), x()), "equal method(x message:m expected:3)"},
		"tolerance in 5":        {five, bare("assertEquals", num("3"), x(), num("1")), "equal close(x expected:3 tolerance:1)"},
		"message or tolerance":  {five, bare("assertEquals", num("3"), x(), st.Name("y")), "equal(x)?"},
		"both in 4":             {four, bare("assertEquals", text("m"), num("3"), x(), num("1")), "equal close(x message:m expected:3 tolerance:1)"},
		"too many":              {five, bare("assertEquals", num("3"), x(), num("1"), text("m"), text("n")), "?"},
		"truth":                 {five, bare("assertTrue", x()), "truthy(x) assumed"},
		"truth of a comparison": {five, bare("assertTrue", binary("eq", x(), num("3"))), "truthy(operator)"},
		"truth of a sum":        {five, bare("assertTrue", binary("add", x(), num("3"))), "truthy(operator) assumed"},
		"truth of a function":   {five, bare("assertTrue", lambda(x())), "truthy(lambda called)"},
		"truth of a member":     {five, bare("assertTrue", st.Dot(x(), "ready")), "truthy(member) assumed"},
		"truth of a reference":  {five, bare("assertTrue", reference(x(), "ready")), "truthy(member called)"},
		"truth in 4":            {four, bare("assertTrue", text("m"), x()), "truthy(x message:m)"},
		"failure":               {five, bare("assertThrows", st.Name("Shop"), lambda(x()), text("m")), "must_fail subtype(lambda failure:Shop message:m)"},
		"failure of one class":  {five, bare("assertThrowsExactly", st.Name("Shop"), lambda(x())), "must_fail exact(lambda failure:Shop)"},
		"failure in 4":          {four, bare("assertThrows", text("m"), st.Name("Shop"), lambda(x())), "must_fail subtype(lambda message:m failure:Shop)"},
		"matcher":               {four, that(bare("is", num("3"))), "equal deep method(x expected:3)"},
		"matcher in a matcher":  {four, that(bare("is", bare("not", bare("equalTo", num("3"))))), "not_equal deep method(x expected:3)"},
		"value or matcher":      {four, that(bare("is", st.Name("y"))), "equal deep method(x expected:y) assumed"},
		"no matcher":            {four, that(num("3")), "(x)?"},
		"reason":                {four, bare("assertThat", text("m"), x(), bare("greaterThan", num("3"))), "gt(x message:m bound:3)"},
		"size":                  {four, that(bare("hasSize", num("3"))), "equal(x expected:3)"},
		"entry":                 {four, that(bare("hasEntry", text("k"), num("3"))), "contains deep method(x key:k expected:3)"},
		"entry by a matcher":    {four, that(bare("hasEntry", bare("equalTo", text("k")), num("3"))), "contains deep method(x expected:3)?"},
		"elements":              {four, that(bare("contains", num("3"), num("4"))), "equal deep method(x item:3 item:4)"},
		"matcher without a row": {four, that(then(bare("either", bare("is", num("3"))), "or", bare("is", num("4")))), "(x)?"},
		"text":                  {four, that(bare("containsString", text("a"))), "contains(x expected:a)"},
		"no text":               {four, that(bare("not", bare("containsString", text("a")))), "excludes(x expected:a)"},
		"null":                  {four, that(bare("nullValue")), "absent(x)"},
	} {
		tree := st.File(t, st.Surface(t, "java"), "x", c.source)
		in := Context{Program: static{from: c.from}, Set: frameworks.Builtin()}
		if got := said(Read(in, tree.Root().One(syntax.PartItems))); got != c.want {
			t.Errorf("%s:\ngot  %s\nwant %s", name, got, c.want)
		}
	}
}

func TestResultOfTheFunction(t *testing.T) {
	t.Parallel()
	in := Context{Program: static{from: []string{"org.junit.jupiter.api.Assertions"}}, Set: frameworks.Builtin()}
	for name, want := range map[string]string{"assertDoesNotThrow": "result", "assertInstanceOf": "subject", "assertNull": "nothing"} {
		one := st.File(t, st.Surface(t, "java"), "x", bare(name, lambda(st.Name("x")), st.Name("y"))).Root().One(syntax.PartItems)
		if e, ok := Read(in, one); !ok || e.Value.Is != want {
			t.Errorf("%s: got %+v", name, e.Value)
		}
	}
}
