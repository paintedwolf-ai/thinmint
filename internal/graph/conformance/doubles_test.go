package conformance_test

import (
	"slices"
	"strings"
	"testing"
)

// noMatch is for a comparison that is no echo. T602 leaves it open as long as it
// also asks whether the literal on the other side came from a double.
const noMatch = "clear unknown"

// doubled are small files about doubles, with the rule that reads them and its
// answer. Each group has a control that differs in one place.
var doubled = []struct {
	name, surface, rule, want string
	source                    string
}{
	{"unset member", "py", "T608", "match", "c = MagicMock()\n    assert c.total()"},
	{"unset member of a member", "py", "T608", "match", "c = MagicMock()\n    assert c.items.total()"},
	{"set member", "py", "T608", "clear", "c = MagicMock()\n    c.total.return_value = 5\n    assert c.total() == 5"},
	{"member given to the maker", "py", "T608", "clear", "c = MagicMock(total=f)\n    assert c.total()"},
	{"another member than the one given", "py", "T608", "match", "c = MagicMock(total=f)\n    assert c.size()"},
	{"members given out of sight", "py", "T608", "unknown", "c = MagicMock(**f)\n    assert c.total()"},
	{"members that a type may fix", "py", "T608", "unknown", "c = MagicMock(spec=f)\n    assert c.total()"},
	{"members that no type fixes", "py", "T608", "match", "c = MagicMock(spec=None)\n    assert c.total()"},
	{"members that a type fixes", "py", "T608", "unknown", "c = create_autospec(f)\n    assert c.total()"},
	{"set where a type fixes the members", "py", "T608", "clear unknown", "c = MagicMock(spec=f)\n    c.total.return_value = 5\n    assert c.total() == 5"},
	{"set through the result", "py", "T608", "clear", "c = MagicMock()\n    c.open.return_value.read.return_value = 5\n    assert c.open().read()"},
	{"another member of the result", "py", "T608", "match", "c = MagicMock()\n    c.open.return_value.read.return_value = 5\n    assert c.open().close()"},
	{"result set later", "py", "T608", "clear", "c = MagicMock()\n    c.open.return_value.size = 5\n    assert c.open().size"},
	{"set on one path", "py", "T608", "unknown", "c = MagicMock()\n    if f():\n        c.total.return_value = 5\n    assert c.total()"},
	{"count of calls", "py", "T608", "clear", "c = MagicMock()\n    c.total()\n    assert c.total.call_count == 1"},
	{"whether called", "py", "T608", "clear", "c = MagicMock()\n    c.total()\n    assert c.total.called"},
	{"patched", "py", "T608", "match", "with patch('shop.price') as p:\n        assert p.total()"},
	{"patched async function", "py", "T608", "unknown", "with patch('shop.fetch') as p:\n        assert p()"},
	{"member of the double and not of its result", "py", "T608", "match", "c = MagicMock()\n    c.open.read.return_value = 5\n    assert c.open().read()"},

	{"echo", "py", "T602", "match", "c = MagicMock()\n    c.total.return_value = 5\n    assert c.total() == 5"},
	{"echo of the maker", "py", "T602", "match", "c = MagicMock(return_value=5)\n    assert c() == 5"},
	{"echo through the result", "py", "T602", "match", "c = MagicMock()\n    c.open.return_value.read.return_value = 5\n    assert c.open().read() == 5"},
	{"echo of a double in a member", "py", "T602", "match", "c = MagicMock(total=MagicMock(return_value=5))\n    assert c.total() == 5"},
	{"awaited echo", "py", "T602", "match", "c = AsyncMock(return_value=5)\n    assert await c() == 5"},
	{"echo that is not awaited", "py", "T602", noMatch, "c = AsyncMock(return_value=5)\n    assert c() == 5"},
	{"member of an async double", "py", "T602", "match", "c = AsyncMock()\n    c.get.return_value = 5\n    assert await c.get() == 5"},
	{"member that is not awaited", "py", "T602", noMatch, "c = AsyncMock()\n    c.get.return_value = 5\n    assert c.get() == 5"},
	{"patched function", "py", "T602", "match", "with patch('shop.price') as p:\n        p.return_value = 5\n        assert shop.price(1) == 5"},
	{"patched async function", "py", "T602", "unknown", "with patch('shop.fetch') as p:\n        p.return_value = 5\n        assert shop.fetch(1) == 5"},
	{"patched function of another package", "py", "T602", "unknown", "with patch('other.fetch') as p:\n        p.return_value = 5\n        assert p(1) == 5"},
	{"another value", "py", "T602", noMatch, "c = MagicMock()\n    c.total.return_value = 5\n    assert c.total() == 6"},
	{"echo beside a check of the call", "py", "T602", "clear", "c = MagicMock()\n    c.total.return_value = 5\n    assert c.total() == 5\n    c.total.assert_called_once()"},
	{"echo set on one path", "py", "T602", "unknown", "c = MagicMock()\n    c.total.return_value = 5\n    if f():\n        c.total.return_value = 6\n    assert c.total() == 5"},

	{"any argument", "py", "T610", "match", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)"},
	{"one argument", "py", "T610", "clear", "c = MagicMock()\n    c.put(1, 2)\n    c.put.assert_called_once_with(ANY, 2)"},
	{"an argument with a label", "py", "T610", "clear", "c = MagicMock()\n    c.put(1, b=2)\n    c.put.assert_called_with(ANY, b=2)"},
	{"any inside an argument", "py", "T610", "clear", "c = MagicMock()\n    c.put([1])\n    c.put.assert_called_with([ANY])"},
	{"another any", "py", "T610", "clear", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(OTHER)"},
	{"no arguments", "py", "T610", "clear", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called()"},

	{"any argument", "js", "T610", "match", "const c = vi.fn();\n  c(1);\n  expect(c).toHaveBeenCalledWith(expect.anything());"},
	{"one argument", "js", "T610", "clear", "const c = vi.fn();\n  c(1, 2);\n  expect(c).toHaveBeenCalledWith(expect.anything(), 2);"},
	{"never with any argument", "js", "T610", "clear", "const c = vi.fn();\n  expect(c).not.toHaveBeenCalledWith(expect.anything());"},
	{"echo", "js", "T602", "match", "const c = vi.fn().mockReturnValue(5);\n  expect(c()).toBe(5);"},
	{"another value", "js", "T602", noMatch, "const c = vi.fn().mockReturnValue(5);\n  expect(c()).toBe(6);"},
	{"echo beside a check of the call", "js", "T602", "clear", "const c = vi.fn().mockReturnValue(5);\n  expect(c()).toBe(5);\n  expect(c).toHaveBeenCalledTimes(1);"},
	{"echo after clearing the calls", "js", "T602", "match", "const c = vi.fn().mockReturnValue(5);\n  c.mockClear();\n  expect(c()).toBe(5);"},
	{"echo after clearing what is set", "js", "T602", noMatch, "const c = vi.fn().mockReturnValue(5);\n  c.mockReset();\n  expect(c()).toBe(5);"},

	{"any argument of an expected call", "go", "T610", "match", "m.On(\"Get\", mock.Anything).Return(5)\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	{"one argument of an expected call", "go", "T610", "clear", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	{"a call that may come", "go", "T610", noMatch, "m.On(\"Get\", mock.Anything).Return(5).Maybe()\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	{"an expected call that nothing verifies", "go", "T610", noMatch, "m.On(\"Get\", mock.Anything).Return(5)\n\tPrice(m)"},
	{"any argument of a call", "go", "T610", "match", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertCalled(t, \"Get\", mock.Anything)"},
	{"one argument of a call", "go", "T610", "clear", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertCalled(t, \"Get\", 1)"},
	{"never with any argument", "go", "T610", "clear", "Price(nil)\n\tm.AssertNotCalled(t, \"Get\", mock.Anything)"},
	{"an expected call that is verified", "go", "T702", "clear", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	{"an expected call that nothing verifies", "go", "T702", noMatch, "m.On(\"Get\", 1).Return(5)\n\tPrice(m)"},

	{"check of a call", "py", "T702", "clear", "c = MagicMock()\n    shop.price(c)\n    c.put.assert_called_once_with(1)"},
	{"check of its record", "py", "T702", "clear", "c = MagicMock()\n    shop.price(c)\n    assert c.put.call_args_list == [1]"},
	{"a double without a check", "py", "T702", "match", "c = MagicMock()\n    shop.price(c)"},
	{"check without what it compares with", "py", "T702", noMatch, "c = MagicMock()\n    unittest.TestCase().assertEqual(shop.price(c))"},
	{"check of an awaited call", "py", "T702", noMatch, "c = AsyncMock()\n    shop.price(c)\n    c.put.assert_awaited_once_with(1)"},
	{"any argument of an awaited call", "py", "T610", "match unknown", "c = AsyncMock()\n    await c.put(1)\n    c.put.assert_awaited_once_with(ANY)"},
	{"generated, verified by its maker", "go", "T702", noMatch, "s := NewMockSource(t)\n\ts.EXPECT().Get(1).Return(5)\n\tPrice(s)"},
	{"generated out of sight", "go", "T702", noMatch, "s := NewMockOther(t)\n\ts.EXPECT().Get(1).Return(5)\n\tPrice(s)"},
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
				"shop.py":      "def price(x):\n    return x * 2\n\n\nasync def fetch(x):\n    return x\n",
				"test_shop.py": "import shop\nimport unittest\nfrom other import OTHER, f\nfrom unittest.mock import ANY, AsyncMock, MagicMock, create_autospec, patch\n\n\nasync def test_it():\n    " + c.source + "\n",
			}
			if c.surface == "go" {
				files = map[string]string{
					"shop.go":      "package shop\n\ntype Source interface{ Get(n int) int }\n\nfunc Price(s Source) int { return s.Get(1) * 2 }\n",
					"mock_test.go": generated,
					"shop_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/mock\"\n)\n\ntype store struct{ mock.Mock }\n\nfunc (s *store) Get(n int) int { return s.Called(n).Int(0) }\n\nfunc TestIt(t *testing.T) {\n\tm := new(store)\n\t" + c.source + "\n}\n",
				}
			}
			if c.surface == "js" {
				files = map[string]string{"shop.test.js": "import { expect, test, vi } from 'vitest';\ntest('it', () => {\n  " + c.source + "\n});\n"}
			}
			p := pair{Surface: c.surface, Rule: c.rule}
			if got, detail, r := answer(plan, p, &pairCase{Expect: strings.Fields(c.want), files: files}); !slices.Contains(strings.Fields(c.want), got) {
				t.Errorf("got %s, want %s: %s [%s]\n%s", got, c.want, detail, r.reasons(), c.source)
			}
		})
	}
}

// TestExamplesAboutDoubles runs the rules' own examples that need doubles. T309
// and T681 need to know that a result comes from no double.
func TestExamplesAboutDoubles(t *testing.T) {
	plan := *pairPlan(t)
	for _, rule := range plan.Rules {
		if !slices.Contains([]string{"T309", "T602", "T608", "T609", "T610", "T681"}, rule.ID) {
			continue
		}
		for _, ex := range rule.Examples {
			if ex.Surface != "py" && ex.Surface != "go" {
				continue
			}
			t.Run(rule.ID+"/"+ex.Name, func(t *testing.T) {
				if got, detail := exemplified(plan, rule, ex); detail != "" || got != ex.Expect {
					t.Errorf("got %s, want %s; %s", got, ex.Expect, detail)
				}
			})
		}
	}
}
