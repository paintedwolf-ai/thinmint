package resolve

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestGoNames(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod":   "module example.com/shop\n",
		"tax/a.go": "package taxes\n\nfunc Add(n int) int { return n }\n",
		"cart.go":  "package shop\n\ntype Cart struct{ Items []Item }\n\ntype Item struct{ base }\n\nfunc (c *Cart) Total() int { return 0 }\n\nfunc New() (*Cart, error) { return nil, nil }\n",
		"base.go":  "package shop\n\ntype base struct{}\n\nfunc (base) Name() string { return \"\" }\n\nvar limit = 3\n",
		"cart_test.go": `package shop

import (
	"testing"

	"example.com/shop/none"
	"example.com/shop/tax"
	req "github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
)

type Shop struct{ suite.Suite }

func (s *Shop) TestIt() {
	s.Equal(1, 1) //1
}

func TestCart(t *testing.T) {
	c, err := New() //2
	c.Total() //3
	req.NoError(t, err) //4
	taxes.Add(limit) //5
	none.F() //6
	t.Run("x", func(t *testing.T) {
		t.Errorf("x") //7
		c.Total() //8
	})
	for _, item := range c.Items {
		item.Name() //9
	}
	c.Gone() //10
	len(c.Items) //11
	limit := limit //12
	_ = limit //13
	helper() //14
	var any interface{}
	switch v := any.(type) {
	case *Cart:
		v.Total() //15
	case Item:
		v.Total() //16
	case Item, *Cart:
		v.Total() //17
	}
}
`,
	})
	expect(t, p, "cart_test.go", []want{
		{"//1", "s.Equal", "external github.com/stretchr/testify/suite.Suite.Equal"},
		{"//2", "New", "cart.go:9 function"},
		{"//3", "c.Total", "cart.go:7 function"},
		{"//4", "req.NoError", "external github.com/stretchr/testify/require.NoError"},
		{"//5", "taxes.Add", "a.go:3 function"},
		{"//5", "limit", "base.go:7 name"},
		{"//6", "none.F", "unknown"},
		{"//7", "t.Errorf", "external testing.T.Errorf"},
		{"//8", "c.Total", "cart.go:7 function"},
		{"//9", "item.Name", "base.go:5 function"},
		{"//10", "c.Gone", "unknown"},
		{"//11", "len", "external builtin.len"},
		{"//13", "limit", "cart_test.go:33 name"},
		{"//14", "helper", "unknown"},
		{"//15", "v.Total", "cart.go:7 function"},
		{"//16", "v.Total", "unknown"},
		{"//17", "v.Total", "unknown"},
	})
	if id := p.Identity(at(t, p, "cart_test.go", "//13", "limit")); id.Binding.Scope.Kind() == syntax.Module {
		t.Errorf("the local is taken for the variable of the package")
	}
}

// The argument of new is a type or a value, and a name can be either.
func TestGoNewOfANameOrAValue(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"a.go": `package shop

type Cart struct{}

func (Cart) Total() int { return 0 }

type Carts []Cart

func (Carts) Total() int { return 0 }

func Make() Cart { return Cart{} }

func F(cart Cart, at *Cart, carts Carts, i int) {
	a := new(Cart)
	a.Total() //1
	b := new(cart)
	b.Total() //2
	c := new(Cart{})
	c.Total() //3
	d := new(Make())
	d.Total() //4
	e := new(*at)
	e.Total() //5
	g := new(carts[i])
	g.Total() //7
	h := new(1)
	h.Total() //8
	j := new(gone)
	j.Total() //9
	k := new(carts)
	k.Total() //10
}
`,
	})
	const cart = "a.go:5 function"
	expect(t, p, "a.go", []want{
		{"//1", "a.Total", cart},
		{"//2", "b.Total", cart},
		{"//3", "c.Total", cart},
		{"//4", "d.Total", cart},
		{"//5", "e.Total", cart},
		{"//7", "g.Total", "unknown"},
		{"//8", "h.Total", "unknown"},
		{"//9", "j.Total", "unknown"},
		{"//10", "k.Total", "a.go:9 function"},
	})
}

// An unused import does not compile, so uses can prove what a package outside
// the tree is called. Where they leave two names, the path only suggests one.
func TestGoPackageNames(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"the only name that nothing declares": {
			map[string]string{"a.go": "package m\n\nimport \"x.org/check\"\n\nvar local struct{ F int }\n\nfunc F() {\n\tcheck.Do() //1\n\t_ = local.F\n}\n"},
			"external x.org/check.Do"},
		"another name than the path has": {
			map[string]string{"a.go": "package m\n\nimport \"x.org/go-check.v3\"\n\nfunc F() {\n\tcheck.Do() //1\n}\n"},
			"external x.org/go-check.v3.Do"},
		"version at the end of a path": {
			map[string]string{"a.go": "package m\n\nimport (\n\t\"x.org/check/v5\"\n\t\"x.org/other.v3\"\n)\n\nfunc F() {\n\tcheck.Do() //1\n\tother.Do()\n}\n"},
			"external x.org/check/v5.Do assumed"},
		"two packages and two names": {
			map[string]string{"a.go": "package m\n\nimport (\n\t\"x.org/check\"\n\t\"x.org/other\"\n)\n\nfunc F() {\n\tcheck.Do() //1\n\tother.Do()\n}\n"},
			"external x.org/check.Do assumed"},
		"another file has only one of the two": {
			map[string]string{
				"a.go": "package m\n\nimport (\n\t\"x.org/check\"\n\t\"x.org/other\"\n)\n\nfunc F() {\n\tcheck.Do() //1\n\tother.Do()\n}\n",
				"b.go": "package m\n\nimport \"x.org/other\"\n\nfunc G() { other.Do() }\n",
			},
			"external x.org/check.Do"},
		"another file imports it with another": {
			map[string]string{
				"a.go": "package m\n\nimport (\n\t\"x.org/check\"\n\t\"x.org/other\"\n)\n\nfunc F() {\n\tcheck.Do() //1\n\tother.Do()\n}\n",
				"b.go": "package m\n\nimport (\n\t\"x.org/check\"\n\t\"x.org/third\"\n)\n\nfunc G() {\n\tcheck.Do()\n\tthird.Do()\n}\n",
			},
			"external x.org/check.Do"},
		"a name that no file read declares": {
			map[string]string{"a.go": "package m\n\nimport \"x.org/check\"\n\nfunc F() {\n\tcheck.Do() //1\n\telsewhere.Do()\n}\n"},
			"external x.org/check.Do assumed"},
	} {
		t.Run(name, func(t *testing.T) {
			c.files["go.mod"] = "module ex.com/m\n"
			expect(t, project(t, nil, c.files), "a.go", []want{{"//1", "check.Do", c.want}})
		})
	}
}

// What a parameter of an interface type holds is the caller's to know. The
// member then leads to the method of what was passed.
func TestMemberOfWhatACallerPasses(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod":    "module ex.com/m\n",
		"prod.go":   "package p\n\ntype Store interface{ Save(n int) error }\n\nfunc run(s Store) error {\n\treturn s.Save(3) //1\n}\n",
		"a_test.go": "package p\n\ntype kept struct{ last int }\n\nfunc (k *kept) Save(n int) error { k.last = n; return nil }\n\ntype other struct{}\n\nfunc test() {\n\tk := &kept{}\n\trun(k) //2\n\to := other{}\n\trun(o) //3\n}\n",
	})
	call := at(t, p, "prod.go", "//1", "s.Save")
	if fns, complete, _ := p.Functions(call); complete || len(fns) > 0 {
		t.Errorf("without the caller: %d functions, complete %v; any type can be behind the interface", len(fns), complete)
	}
	id := p.Member(p.Type(at(t, p, "a_test.go", "//2", "k")), call)
	if id.Outcome != Definite || id.Decl.Tree().Path() != "a_test.go" || id.Decl.Kind() != syntax.Function {
		t.Errorf("with what the caller passes: %s (%s), want the method of kept", said(id), id.Reason)
	}
	if id := p.Member(p.Type(at(t, p, "a_test.go", "//3", "o")), call); id.Outcome != Unknown {
		t.Errorf("a type without the method: %s, want unknown", said(id))
	}
}

// A table can state the type that a function outside the tree gives. What the
// tree declares comes first.
func TestResultOfACallOutsideTheTree(t *testing.T) {
	t.Parallel()
	p := project(t, rows{
		"x.org/suite.Suite": {"T", "Name"},
		"testing.T":         {"Fatal"},
		"gives":             {"x.org/suite.Suite.T testing.T"},
	}, map[string]string{
		"go.mod": "module ex.com/m\n",
		"a.go": `package m

import "x.org/suite"

type Shop struct{ suite.Suite }

type Own struct{ suite.Suite }

func (o Own) T() Log { return Log{} }

type Log struct{}

func (l Log) Fatal() {}

func (s Shop) Test(o Own) {
	s.T().Fatal() //1
	h := s.T()
	h.Fatal() //2
	o.T().Fatal() //3
	s.Name().Fatal() //4
	a, b := s.T()
	a.Fatal() //5
}
`,
	})
	for _, c := range []struct{ mark, text, want string }{
		{"//1", "s.T().Fatal", "testing.T.Fatal"},
		{"//2", "h.Fatal", "testing.T.Fatal"},
		{"//3", "o.T().Fatal", "function"},
		{"//4", "s.Name().Fatal", ""},
		{"//5", "a.Fatal", ""},
	} {
		id := p.Identity(at(t, p, "a.go", c.mark, c.text))
		got := ""
		switch id.Outcome {
		case External:
			got = id.FullName()
		case Definite:
			got = string(id.Decl.Kind())
		}
		if got != c.want {
			t.Errorf("%s: got %q (%s), want %q", c.text, got, id.Reason, c.want)
		}
	}
}

// The shortest way to an embedded type decides, also if a longer one leads to
// it as well.
func TestGoTypeEmbeddedOnTwoWays(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod": "module ex.com/m\n",
		"a.go": `package m

type Base struct{ Rate int }

type Deep struct {
	Base
	Rate int
}

type Middle struct{ Deep }

type Near struct {
	Base
	Middle
}

type Far struct{ Middle }

func F(near Near, far Far) {
	_ = near.Rate //1
	_ = far.Rate  //2
}
`,
	})
	expect(t, p, "a.go", []want{{"//1", "near.Rate", "a.go:3 field"}, {"//2", "far.Rate", "a.go:7 field"}})
}

// A function with its type arguments is still that function, and an item of a
// list of functions is none that is known.
func TestGoTypeArgumentsOfACall(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod": "module ex.com/m\n",
		"a.go": `package m

type T struct{}

func each[In any](in In) {}
func both[A, B any](a A, b B) {}

var list = []func(int){each[int]}

func F(i int) {
	each[int](1) //1
	each[any](1) //2
	each[[]int](nil) //3
	each[T](T{}) //4
	both[int, T](1, T{}) //5
	list[i](1) //6
	list[0](1) //7
	table[first](1) //8
}

const first = "a"

var table = map[string]func(int){}
`,
	})
	for _, w := range []want{
		{"//1", "each", "a.go:5 function"}, {"//2", "each", "a.go:5 function"}, {"//3", "each", "a.go:5 function"},
		{"//4", "each", "a.go:5 function"}, {"//5", "both", "a.go:6 function"}, {"//6", "list", "unknown"}, {"//7", "list", "unknown"}, {"//8", "table", "unknown"},
	} {
		n := at(t, p, "a.go", w.mark, w.text)
		for n.Kind() != syntax.Call && n.Parent().Valid() {
			n = n.Parent()
		}
		if got := said(p.Identity(n)); got != w.is {
			t.Errorf("%s: %s %s, want %s", w.mark, n.Kind(), got, w.is)
		}
	}
}

func TestGoReceiverSelection(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod":        "module sample.org/store\n",
		"other/cart.go": "package other\ntype Cart struct{}\nfunc (Cart) Save() {}\n",
		"methods.go": `package store

func (Cart) Save() {}
func (*Cart) Undo() {}
func (Backup) Save() {}
`,
		"use.go": `package store

type Cart struct{}
type Backup struct{}
type Wrapped struct{ Cart }
type Mixed struct{ Cart; Backup }

func use(c Cart, w Wrapped, m Mixed) {
	c.Save() //1
	w.Save() //2
	m.Save() //3
	c.Undo() //4
	m.Backup.Save() //5
}
`,
	})
	lookup := func(mark, text string) Identity {
		return p.Identity(at(t, p, "use.go", mark, text))
	}
	method := func(mark, text, name string) syntax.Node {
		t.Helper()
		id := lookup(mark, text)
		if id.Outcome != Definite || len(id.Assumed) != 0 || id.Decl.Kind() != syntax.Function || id.Decl.Tree().Path() != "methods.go" || id.Decl.Name() != name {
			t.Fatalf("%s resolved to %s, want method %s in methods.go", text, said(id), name)
		}
		return id.Decl
	}
	save := method("//1", "c.Save", "Save")
	undo := method("//4", "c.Undo", "Undo")
	backup := method("//5", "m.Backup.Save", "Save")
	if save == backup || method("//2", "w.Save", "Save") != save {
		t.Error("promotion or receiver identity was lost")
	}
	mixed := lookup("//3", "m.Save")
	if mixed.Outcome != Unknown || len(mixed.Candidates) != 2 || !slices.Contains(mixed.Candidates, save) || !slices.Contains(mixed.Candidates, backup) {
		t.Errorf("got %s with %d candidates, want both promoted methods", said(mixed), len(mixed.Candidates))
	}
	cart := p.Type(at(t, p, "use.go", "//1", "c")).Decl
	if methods := p.query().added(p.partsOf(cart), "Save"); len(methods) != 1 || methods[0].node() != save {
		t.Errorf("got %d candidates, want only Cart.Save", len(methods))
	}
	applied, open := p.query().own(p.partsOf(cart), "Save", functionSpace, at(t, p, "use.go", "//1", "c.Save"))
	if open || len(applied) != 1 {
		t.Fatalf("got %d applied methods, open=%t", len(applied), open)
	}
	d := applied[0]
	if d.home != cart || d.node() != save || d.typ() != save.One(syntax.PartReceiver).One(syntax.PartType) || d.value().Valid() || d.said().Valid() {
		t.Error("applying Save to Cart changed its source or receiver")
	}
	methods := p.Declares(cart)
	if !slices.Contains(methods, save) || !slices.Contains(methods, undo) {
		t.Error("full declaration listing lost a method after a named lookup")
	}
}
