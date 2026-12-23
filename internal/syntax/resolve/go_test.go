package resolve

import (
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
		{"//1", "s.Equal", "external github.com/stretchr/testify/suite.Suite.Equal assumed"},
		{"//2", "New", "cart.go:9 function"},
		{"//3", "c.Total", "cart.go:7 function"},
		{"//4", "req.NoError", "external github.com/stretchr/testify/require.NoError"},
		{"//5", "taxes.Add", "a.go:3 function"},
		{"//5", "limit", "base.go:7 name"},
		{"//6", "none.F", "unknown"},
		{"//7", "t.Errorf", "external testing.T.Errorf assumed"},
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

func Guess() any { return Cart{} }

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
	f := new(Guess())
	f.Total() //6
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
		{"//6", "f.Total", "unknown"},
		{"//7", "g.Total", "unknown"},
		{"//8", "h.Total", "unknown"},
		{"//9", "j.Total", "unknown"},
		{"//10", "k.Total", "a.go:9 function"},
	})
}
