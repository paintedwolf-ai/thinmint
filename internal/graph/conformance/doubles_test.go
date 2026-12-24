package conformance_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// doubled are small files about doubles, with the rule that reads them and its
// answer. Each group has a control that differs in one place.
var doubled = []struct {
	name, surface, rule, want string
	source                    string
}{
	{"concrete call", "go", "calls_resolved", "match", "r := &rate{}\n\tDouble(r.Get(2))"},
	{"a method through an interface", "go", "calls_resolved", "match", "r := &rate{}\n\tPrice(r)"},
	{"a plain method on a fresh embedded mock without verification", "go", "check_reachable", "clear", "Double(m.Load(1))"},
	{"an expected call that is verified", "go", "check_reachable", "match", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	// The double itself panics for a call that it does not expect.
	{"direct return through Called", "go", "calls_resolved", "unknown", "m.On(\"Get\", 1).Return(5)\n\tDouble(m.Get(1))"},
	{"an expected call that nothing verifies", "go", "calls_resolved", "unknown", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)"},

	{"an expected call of a double that nothing uses", "go", "check_reachable", "clear", "m.On(\"Get\", 1).Return(5)\n\tDouble(3)"},
	{"a double that other code gets", "go", "calls_resolved", "unknown", "m.On(\"Get\", 1).Return(5)\n\tDouble(3)\n\tverify(t, m)"},

	{"check of a call", "py", "check_reachable", "match", "c = MagicMock()\n    shop.price(c)\n    c.put.assert_called_once_with(1)"},
	{"check of its record", "py", "check_reachable", "match", "c = MagicMock()\n    shop.price(c)\n    assert c.put.call_args_list == [1]"},
	{"a double without a check", "py", "check_reachable", "clear", "c = MagicMock()\n    shop.price(c)"},
	{"check without what it compares with", "py", "check_reachable", "match", "c = MagicMock()\n    unittest.TestCase().assertEqual(shop.price(c))"},
	{"check of an awaited call", "py", "check_reachable", "match", "c = AsyncMock()\n    shop.price(c)\n    c.put.assert_awaited_once_with(1)"},
	{"generated, verified by its maker", "go", "check_reachable", "match", "s := NewMockSource(t)\n\ts.EXPECT().Get(1).Return(5)\n\tPrice(s)"},
	{"generated out of sight", "go", "calls_resolved", "unknown", "s := NewMockOther(t)\n\ts.EXPECT().Get(1).Return(5)\n\tPrice(s)"},
}

// generated is what mockery writes for the interface of the Go cases.
const generated = `package shop

import "github.com/stretchr/testify/mock"

type MockSource struct{ mock.Mock }

type MockSource_Expecter struct{ mock *mock.Mock }

func (_m *MockSource) EXPECT() *MockSource_Expecter { return &MockSource_Expecter{mock: &_m.Mock} }

func (_m *MockSource) Get(n int) int { return _m.Called(n).Get(0).(int) }

type MockSource_Get_Call struct{ *mock.Call }

func (_e *MockSource_Expecter) Get(n interface{}) *MockSource_Get_Call {
	return &MockSource_Get_Call{Call: _e.mock.On("Get", n)}
}

func (_c *MockSource_Get_Call) Return(r int) *MockSource_Get_Call {
	_c.Call.Return(r)
	return _c
}

func NewMockSource(t interface {
	mock.TestingT
	Cleanup(func())
}) *MockSource {
	m := &MockSource{}
	m.Mock.Test(t)
	t.Cleanup(func() { m.AssertExpectations(t) })
	return m
}
`

func TestDoublesThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	for _, c := range doubled {
		t.Run(c.surface+"/"+c.rule+"/"+c.name, func(t *testing.T) {
			files := map[string]string{
				"shop.py":      "def price(x):\n    return x * 2\n",
				"test_shop.py": "import shop\nimport unittest\nfrom unittest.mock import AsyncMock, MagicMock\n\n\ndef test_it():\n    " + c.source + "\n",
			}
			if c.surface == "go" {
				files = goDoubleFiles(c.source)
			}
			p := pair{Surface: c.surface, Rule: c.rule}
			got, detail, r := answer(plan, p, &pairCase{Expect: strings.Fields(c.want), files: files})
			settle(t, c.surface+"/"+c.rule+"/"+c.name, slices.Contains(strings.Fields(c.want), got), got == "unknown",
				fmt.Sprintf("got %s, want %s: %s [%s]\n%s", got, c.want, detail, r.reasons(), c.source))
		})
	}
}

// Check the value that later calls and writes see, including when the
// allowed members of a double depend on a type from outside the project.
func TestDoubleMembers(t *testing.T) {
	const setup = "from unittest.mock import MagicMock, create_autospec\nfrom other import f\n\ndef test_it():\n    "
	subject := func(source string) *graph.Value {
		t.Helper()
		x := lowered(t, python(setup+source+"\n"))
		if len(x.Checks) != 1 || len(x.Checks[0].Operands) == 0 {
			t.Fatalf("missing checked value in %s", source)
		}
		return x.Checks[0].Operands[0]
	}
	for _, c := range []struct {
		source string
		open   bool
	}{
		{"c = MagicMock()\n    assert c.total()", false},
		{"c = MagicMock(spec=None)\n    assert c.total()", false},
		{"c = MagicMock(total=f)\n    assert c.size()", false},
		{"c = MagicMock()\n    assert c.items.total()", false},
		{"c = MagicMock(**f)\n    assert c.total()", true},
		{"c = MagicMock(spec=f)\n    assert c.total()", true},
		{"c = MagicMock(spec_set=f)\n    assert c.total()", true},
		{"c = create_autospec(f)\n    assert c.size", true},
		{"assert create_autospec(f).total()", true},
		{"c = create_autospec(f)\n    assert c.total()", true},
		{"c = MagicMock()\n    if f():\n        c.total.return_value = 5\n    assert c.total()", true},
	} {
		v := subject(c.source)
		open := v.Unknown || v.Origin != nil && v.Origin.Unknown
		if open != c.open || !open && !v.DoubleAutoMembers {
			t.Errorf("%s: automatic members %v, unknown %v, want unknown %v", c.source, v.DoubleAutoMembers, open, c.open)
		}
	}
	for _, source := range []string{
		"c = MagicMock(size=5)\n    assert c.size",
		"c = MagicMock()\n    c.size = 5\n    assert c.size",
		"c = MagicMock()\n    c.open.return_value.size = 5\n    assert c.open().size",
	} {
		v := subject(source)
		if v.Unknown || v.Double || v.Kind != "number" || v.Raw != "5" {
			t.Errorf("%s: got %s %q, unknown %v, double %v", source, v.Kind, v.Raw, v.Unknown, v.Double)
		}
	}
	for _, record := range []string{"call_count == 1", "called"} {
		v := subject("c = MagicMock()\n    c.total()\n    assert c.total." + record)
		if v.Double || v.Unknown || v.Receiver == nil {
			t.Errorf("%s should read the record of its receiver, got %+v", record, v)
		}
	}
}

func TestLocalDoubleIdentity(t *testing.T) {
	for module, want := range map[string]bool{"unittest.mock": true, "quiet": false} {
		x := lowered(t, map[string]string{
			"quiet.py":  "class MagicMock:\n    def total(self):\n        return 3\n",
			"test_a.py": "def test_a():\n    from " + module + " import MagicMock\n    cart = MagicMock()\n    assert cart.total() == 3\n",
		})
		if len(x.Checks) != 1 || len(x.Checks[0].Operands) != 2 || x.Checks[0].Operands[0].Double != want {
			t.Errorf("checked result from %s.MagicMock should have double=%v", module, want)
		}
	}
}

// TestReplacedConstants reads what a name has while a patch gives it another
// value. Where it gives the name, it says nothing of the value. The check compares
// with an import that is not known.
func TestReplacedConstants(t *testing.T) {
	for name, c := range map[string]struct{ body, want string }{
		"monkeypatch, object and name":   {"monkeypatch.setattr(shop, 'LIMIT', 5)\n    assert shop.LIMIT == other", "5"},
		"monkeypatch, path":              {"monkeypatch.setattr('shop.LIMIT', 5)\n    assert shop.LIMIT == other", "5"},
		"patch":                          {"with patch('shop.LIMIT', 5):\n        assert shop.LIMIT == other", "5"},
		"patch of an object":             {"with patch.object(shop, 'LIMIT', 5):\n        assert shop.LIMIT == other", "5"},
		"imported before":                {"monkeypatch.setattr(shop, 'LIMIT', 5)\n    assert LIMIT == other", "3"},
		"imported after":                 {"monkeypatch.setattr(shop, 'LIMIT', 5)\n    from shop import LIMIT as late\n    assert late == other", "unknown"},
		"another name imported after":    {"monkeypatch.setattr(shop, 'SIZE', 5)\n    from shop import LIMIT as late\n    assert late == other", "3"},
		"function imported after":        {"monkeypatch.setattr(shop, 'price', 5)\n    from shop import price\n    assert price == other", "unknown"},
		"a target that is not known":     {"monkeypatch.setattr(target, name, 5)\n    assert LIMIT == other", "unknown"},
		"read before an unknown target":  {"assert LIMIT\n    monkeypatch.setattr(target, name, 5)\n    assert LIMIT == other", "unknown"},
		"another member of the module":   {"monkeypatch.setattr(shop, 'SIZE', 5)\n    assert LIMIT == other", "3"},
		"unknown name, imported after":   {"monkeypatch.setattr(shop, name, 5)\n    from shop import LIMIT as late\n    assert late == other", "unknown"},
		"member read before":             {"assert shop.LIMIT\n    monkeypatch.setattr(shop, name, 5)\n    assert shop.LIMIT == other", "unknown"},
		"started":                        {"patch('shop.LIMIT', 5).start()\n    assert shop.LIMIT == other", "5"},
		"not started":                    {"patch('shop.LIMIT', 5)\n    assert shop.LIMIT == other", "3 shop.LIMIT"},
		"after the patch has ended":      {"with patch('shop.LIMIT', 5):\n        pass\n    assert shop.LIMIT == other", "3 shop.LIMIT"},
		"after one that two ways give":   {"p, q = patch('shop.LIMIT', 5), patch('shop.LIMIT', 6)\n    a = p if name else q\n    b = a if target else p\n    with b:\n        pass\n    assert shop.LIMIT == other", "3 shop.LIMIT"},
		"during one that two ways give":  {"p, q = patch('shop.LIMIT', 5), patch('shop.LIMIT', 6)\n    a = p if name else q\n    b = a if target else p\n    with b:\n        assert shop.LIMIT == other", "unknown"},
		"read by a function":             {"monkeypatch.setattr(shop, 'LIMIT', 5)\n    assert shop.limit() == other", "unknown shop.limit()"},
		"by its own name in this module": {"monkeypatch.setattr('test_shop.LIMIT', 5)\n    assert LIMIT == other", "5"},
	} {
		x := lowered(t, map[string]string{
			"shop.py":      "LIMIT = 3\nSIZE = 4\n\n\ndef limit():\n    return LIMIT\n\n\ndef price(x):\n    return x\n",
			"test_shop.py": "from unittest.mock import patch\nimport shop\nfrom shop import LIMIT\nfrom away import name, other, target\n\n\ndef test_it(monkeypatch):\n    " + c.body + "\n",
		})
		got := "no check"
		if len(x.Checks) > 0 && len(x.Checks[len(x.Checks)-1].Operands) == 2 {
			v := x.Checks[len(x.Checks)-1].Operands[0]
			if got = v.Raw; v.Unknown {
				got = "unknown"
			}
		}
		if !slices.Contains(strings.Fields(c.want), got) {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}

func goDoubleFiles(body string) map[string]string {
	return map[string]string{
		"shop.go":      "package shop\n\ntype Source interface{ Get(n int) int }\n\nfunc Price(s Source) int { return s.Get(1) * 2 }\n\nfunc Double(n int) int { return n * 2 }\n",
		"mock_test.go": generated,
		"shop_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/mock\"\n)\n\ntype rate struct{}\nfunc (r *rate) Get(n int) int { return n + 1 }\n\ntype store struct{ mock.Mock }\n\nfunc (s *store) Load(id int) int { return id + 1 }\n\nfunc (s *store) Get(n int) int { return s.Called(n).Int(0) }\n\nfunc TestIt(t *testing.T) {\n\tm := &store{}\n\t" + body + "\n}\n",
	}
}

func TestDirectTestifyReturn(t *testing.T) {
	for _, method := range []string{"Get", "Load"} {
		g := lowered(t, goDoubleFiles(`m.On("Get", 1).Return(5)
	Double(m.`+method+`(1))`))
		if g.Failed() || !slices.ContainsFunc(g.Operations, func(op *graph.Operation) bool {
			return op.Name == "Double" && op.Production && !op.Unknown
		}) {
			t.Fatalf("missing known consumer for %s", method)
		}
		for _, name := range []string{"s.Called", "Int"} {
			opaque := slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
				return u.Extent == graph.CallExtent && u.Call != nil && u.Call.Name == name && u.Call.Unknown
			})
			if opaque != (method == "Get") {
				t.Errorf("for %s, opaque %s = %v", method, name, opaque)
			}
		}
	}
}
