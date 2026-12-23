package conformance_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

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
	{"member read where a type fixes the members", "py", "T608", "unknown", "c = create_autospec(f)\n    assert c.size"},
	{"members that a type fixes, at once", "py", "T608", "unknown", "assert create_autospec(f).total()"},
	{"members that a type fixes", "py", "T608", "unknown", "c = create_autospec(f)\n    assert c.total()"},
	{"set where a type fixes the members", "py", "T608", "clear", "c = MagicMock(spec=f)\n    c.total.return_value = 5\n    assert c.total() == 5"},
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
	{"echo that is not awaited", "py", "T602", "clear", "c = AsyncMock(return_value=5)\n    assert c() == 5"},
	{"member of an async double", "py", "T602", "match", "c = AsyncMock()\n    c.get.return_value = 5\n    assert await c.get() == 5"},
	{"member that is not awaited", "py", "T602", "clear", "c = AsyncMock()\n    c.get.return_value = 5\n    assert c.get() == 5"},
	{"patched function", "py", "T602", "match", "with patch('shop.price') as p:\n        p.return_value = 5\n        assert shop.price(1) == 5"},
	{"patched async function", "py", "T602", "unknown", "with patch('shop.fetch') as p:\n        p.return_value = 5\n        assert shop.fetch(1) == 5"},
	{"patched function of another package", "py", "T602", "unknown", "with patch('other.fetch') as p:\n        p.return_value = 5\n        assert p(1) == 5"},
	{"another value", "py", "T602", "clear", "c = MagicMock()\n    c.total.return_value = 5\n    assert c.total() == 6"},
	{"echo beside a check of the call", "py", "T602", "clear", "c = MagicMock()\n    c.total.return_value = 5\n    assert c.total() == 5\n    c.total.assert_called_once()"},
	{"echo set on one path", "py", "T602", "unknown", "c = MagicMock()\n    c.total.return_value = 5\n    if f():\n        c.total.return_value = 6\n    assert c.total() == 5"},

	{"any argument", "py", "T610", "match", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)"},
	{"one argument", "py", "T610", "clear", "c = MagicMock()\n    c.put(1, 2)\n    c.put.assert_called_once_with(ANY, 2)"},
	{"an argument with a label", "py", "T610", "clear", "c = MagicMock()\n    c.put(1, b=2)\n    c.put.assert_called_with(ANY, b=2)"},
	{"any inside an argument", "py", "T610", "clear", "c = MagicMock()\n    c.put([1])\n    c.put.assert_called_with([ANY])"},
	{"another any", "py", "T610", "clear", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(OTHER)"},
	{"no arguments", "py", "T610", "clear", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called()"},

	{"any argument of an expected call", "go", "T610", "match", "m.On(\"Get\", mock.Anything).Return(5)\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	{"one argument of an expected call", "go", "T610", "clear", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	{"a call that may come", "go", "T610", "clear", "m.On(\"Get\", mock.Anything).Return(5).Maybe()\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	{"an expected call that nothing verifies", "go", "T610", "clear", "m.On(\"Get\", mock.Anything).Return(5)\n\tPrice(m)"},
	{"one argument of a call", "go", "T610", "clear", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertCalled(t, \"Get\", 1)"},
	{"one argument of a call that nothing described", "go", "T610", "clear", "Price(m)\n\tm.AssertCalled(t, \"Get\", 1)"},
	{"never with any argument", "go", "T610", "clear", "Price(nil)\n\tm.AssertNotCalled(t, \"Get\", mock.Anything)"},
	{"an expected call that is verified", "go", "T702", "clear", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertExpectations(t)"},
	// The double itself panics for a call that it does not expect.
	{"an expected call that nothing verifies", "go", "T702", "unknown", "m.On(\"Get\", 1).Return(5)\n\tPrice(m)"},

	{"an expected call of a double that nothing uses", "go", "T702", "match", "m.On(\"Get\", 1).Return(5)\n\tDouble(3)"},
	{"a double that other code gets", "go", "T702", "unknown", "m.On(\"Get\", 1).Return(5)\n\tDouble(3)\n\tverify(t, m)"},

	{"check of a call", "py", "T702", "clear", "c = MagicMock()\n    shop.price(c)\n    c.put.assert_called_once_with(1)"},
	{"check of its record", "py", "T702", "clear", "c = MagicMock()\n    shop.price(c)\n    assert c.put.call_args_list == [1]"},
	{"a double without a check", "py", "T702", "match", "c = MagicMock()\n    shop.price(c)"},
	{"check without what it compares with", "py", "T702", "clear", "c = MagicMock()\n    unittest.TestCase().assertEqual(shop.price(c))"},
	{"check of an awaited call", "py", "T702", "clear", "c = AsyncMock()\n    shop.price(c)\n    c.put.assert_awaited_once_with(1)"},
	{"any argument of an awaited call", "py", "T610", "match", "c = AsyncMock()\n    await c.put(1)\n    c.put.assert_awaited_once_with(ANY)"},
	{"generated, verified by its maker", "go", "T702", "clear", "s := NewMockSource(t)\n\ts.EXPECT().Get(1).Return(5)\n\tPrice(s)"},
	{"generated out of sight", "go", "T702", "unknown", "s := NewMockOther(t)\n\ts.EXPECT().Get(1).Return(5)\n\tPrice(s)"},
}

// TestStagedT610DoubleArgumentsThroughCommonTree qualifies the switch-staged
// T610 rule (using sole_passing_path, same_recording, records, and
// complete: item.subject.double) directly against the common tree on positive,
// defeating, and unresolved controls.
func TestStagedT610DoubleArgumentsThroughCommonTree(t *testing.T) {
	plan, err := query.Compile([]query.Source{{
		Name: "staged_t610.yaml",
		Data: []byte(`schema: thinmint.rules/v1
predicates:
- name: path.successful
  params: [{t: Test}, {route: Path}]
  where:
    all:
    - not:
        fact: [skipped, t]
    - not:
        exists:
          from: route.exits
          as: ex
          where:
            any:
            - fact: [exit_kind, ex, fail]
            - all:
              - fact: [exit_kind, ex, throw]
              - not:
                  fact: [exit_caught, ex]
- name: check.presence
  params: [{c: Check}]
  where:
    any:
    - fact: [check_operator, c, present]
    - fact: [check_operator, c, defined]
- name: value.depends_on
  params: [{a: Value}, {b: Value}]
  where:
    any:
    - fact: [same, a, b]
    - fact: [flows_to, b, a]
- name: check.of_arguments
  params: [{t: Test}, {c: Check}, {calls: Value}]
  where:
    any:
    - all:
      - fact: [check_operator, c, interaction]
      - not:
          fact: [check_variant, c, negated]
      - fact: [same, c.subject.double, calls.double]
      - fact: [same_recording, c.subject, calls]
      - exists:
          from: c.operands
          as: arg
          where:
            all:
            - not:
                fact: [same, arg, c.subject]
            - not:
                fact: [wildcard, arg]
    - all:
      - not:
          fact: [check_operator, c, inert]
      - not:
          fact: [check_operator, c, interaction]
      - not:
          call: [check.presence, c]
      - exists:
          from: t.values
          as: held
          where:
            all:
            - fact: [records, held, arguments]
            - fact: [same, held.double, calls.double]
            - fact: [same_recording, held, calls]
            - exists:
                from: c.operands
                as: operand
                where:
                  all:
                  - not:
                      fact: [size, operand]
                  - not:
                      all:
                      - fact: [same, operand, held]
                      - any:
                        - fact: [check_operator, c, truthy]
                        - fact: [check_operator, c, falsy]
                  - call: [value.depends_on, operand, held]
rules:
- id: T610_STAGED
  title: Interaction accepts any arguments (common-tree staged)
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [check_operator, item, interaction]
      - not:
          fact: [check_variant, item, negated]
      - exists:
          from: item.operands
          as: arg
          where:
            fact: [wildcard, arg]
      - every:
          from: item.operands
          as: arg
          where:
            any:
            - fact: [same, arg, item.subject]
            - fact: [wildcard, arg]
      - complete: item.subject.double
      - exists:
          from: test.paths
          as: p
          where:
            all:
            - fact: [contains, p.checks, item]
            - call: [path.successful, test, p]
            - none:
                from: p.checks
                as: other
                where:
                  call: [check.of_arguments, test, other, item.subject]
            - any:
              - fact: [sole_passing_path, test, p]
              - every:
                  from: test.paths
                  as: route
                  where:
                    any:
                    - not:
                        fact: [contains, route.checks, item]
                    - not:
                        call: [path.successful, test, route]
                    - none:
                        from: route.checks
                        as: other
                        where:
                          call: [check.of_arguments, test, other, item.subject]
  witness: paired_slice
  risk: Every argument matcher in this interaction check accepts any value, so wrong arguments still pass.
  advice: Match at least one concrete argument passed to the collaborator.
`),
	}}, engine.Registry())
	if err != nil {
		t.Fatalf("compile staged T610: %v", err)
	}
	rule := plan.Rules[0]
	for _, c := range []struct {
		name, want, source string
	}{
		{"a check of the argument under a condition that no source shows", "unknown", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)\n    if f():\n        assert c.put.call_args.args[0] == 1"},
		{"a check of the argument that never runs", "match", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)\n    if False:\n        assert c.put.call_args.args[0] == 1"},
		{"a check of the argument that always runs", "clear", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)\n    if True:\n        assert c.put.call_args.args[0] == 1"},
		{"a condition without a check of the argument", "match", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)\n    if f():\n        shop.price(1)"},
		{"presence of the record says nothing of the argument", "match", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)\n    assert c.put.call_args is not None"},
		{"truthiness of the record says nothing of the argument", "match", "c = MagicMock()\n    c.put(1)\n    c.put.assert_called_once_with(ANY)\n    assert c.put.call_args"},
		{"a concrete check on another method of the same double", "match", "c = MagicMock()\n    c.put(1)\n    c.get(2)\n    c.put.assert_called_once_with(ANY)\n    c.get.assert_called_once_with(2)"},
		{"a record check on a sibling member of the same double", "match", "c = MagicMock()\n    c.put(1)\n    c.get(2)\n    c.put.assert_called_once_with(ANY)\n    assert c.get.call_args.args[0] == 2"},
		{"a direct call through an alias of the member double clears", "clear", "c = MagicMock()\n    alias = c.put\n    alias(1)\n    c.put.assert_called_once_with(ANY)\n    assert c.put.call_args.args[0] == 1"},
		{"a child member call does not prove a direct parent double call", "unknown", "c = MagicMock()\n    c.other(1)\n    c.assert_called_once_with(ANY)\n    assert c.call_args.args[0] == 1"},
		{"a parent double call does not prove a child member double call", "unknown", "c = MagicMock()\n    c(1)\n    c.put.assert_called_once_with(ANY)\n    assert c.put.call_args.args[0] == 1"},
		{"a looped call at one source site leaves record association unknown", "unknown", "c = MagicMock()\n    for _ in range(2):\n        c.put(1)\n    c.put.assert_any_call(ANY)\n    assert c.put.call_args.args[0] == 1"},
		{"a record checked before a later call of the same double", "unknown", "c = MagicMock()\n    c(1)\n    assert c.call_args.args[0] == 1\n    c(2)\n    c.assert_called_with(ANY)"},
		{"a record checked after a later call cannot clear an earlier wildcard check", "unknown", "c = MagicMock()\n    c(1)\n    c.assert_called_with(ANY)\n    c(2)\n    assert c.call_args.args[0] == 2"},
		{"a helper calling the double twice leaves record association unknown", "unknown", "def both(m):\n        m(1)\n        m(2)\n    c = MagicMock()\n    both(c)\n    c.assert_any_call(ANY)\n    assert c.call_args.args[0] == 2"},
		{"missing call provenance leaves record association unknown", "unknown", "c = MagicMock()\n    c.assert_called_once_with(ANY)\n    assert c.call_args.args[0] == 1"},
		{"multiple distinct calls leave record association unknown", "unknown", "c = MagicMock()\n    c(1)\n    c(2)\n    c.assert_any_call(ANY)\n    assert c.call_args.args[0] == 1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{
				"shop.py":      "def price(x):\n    return x * 2\n",
				"test_shop.py": "import shop\nfrom other import f\nfrom unittest.mock import ANY, MagicMock\n\n\ndef test_it():\n    " + c.source + "\n",
			}
			runSingleExample(t, plan, rule, "py", c.name, c.want, files)
		})
	}
	t.Run("go/any argument of a call", func(t *testing.T) {
		files := map[string]string{
			"shop.go":      "package shop\n\ntype Source interface{ Get(n int) int }\n\nfunc Price(s Source) int { return s.Get(1) * 2 }\n",
			"shop_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/mock\"\n)\n\ntype store struct{ mock.Mock }\n\nfunc (s *store) Get(n int) int { return s.Called(n).Int(0) }\n\nfunc TestIt(t *testing.T) {\n\tm := &store{}\n\tm.On(\"Get\", 1).Return(5)\n\tPrice(m)\n\tm.AssertCalled(t, \"Get\", mock.Anything)\n}\n",
		}
		runSingleExample(t, plan, rule, "go", "any argument of a call", "unknown", files)
	})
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
			runs := ""
			if strings.Contains(c.source, "await ") {
				runs = "@pytest.mark.asyncio\nasync " // without the mark pytest does not run it
			}
			files := map[string]string{
				"shop.py":      "def price(x):\n    return x * 2\n\n\nasync def fetch(x):\n    return x\n",
				"test_shop.py": "import shop\nimport unittest\nimport pytest\nfrom other import OTHER, f\nfrom unittest.mock import ANY, AsyncMock, MagicMock, create_autospec, patch\n\n\n" + runs + "def test_it():\n    " + c.source + "\n",
			}
			if c.surface == "go" {
				files = map[string]string{
					"shop.go":      "package shop\n\ntype Source interface{ Get(n int) int }\n\nfunc Price(s Source) int { return s.Get(1) * 2 }\n\nfunc Double(n int) int { return n * 2 }\n",
					"mock_test.go": generated,
					"shop_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/mock\"\n)\n\ntype store struct{ mock.Mock }\n\nfunc (s *store) Get(n int) int { return s.Called(n).Int(0) }\n\nfunc TestIt(t *testing.T) {\n\tm := &store{}\n\t" + c.source + "\n}\n",
				}
			}
			p := pair{Surface: c.surface, Rule: c.rule}
			got, detail, r := answer(plan, p, &pairCase{Expect: strings.Fields(c.want), files: files})
			settle(t, c.surface+"/"+c.rule+"/"+c.name, slices.Contains(strings.Fields(c.want), got), got == "unknown",
				fmt.Sprintf("got %s, want %s: %s [%s]\n%s", got, c.want, detail, r.reasons(), c.source))
		})
	}
}

// TestExamplesAboutDoubles runs the rules' own examples that need doubles.
func TestExamplesAboutDoubles(t *testing.T) {
	plan := *pairPlan(t)
	for _, rule := range plan.Rules {
		if !slices.Contains([]string{"T602", "T608", "T609", "T610"}, rule.ID) {
			continue
		}
		for _, ex := range rule.Examples {
			if ex.Surface != "py" && ex.Surface != "go" {
				continue
			}
			t.Run(rule.ID+"/"+ex.Name, func(t *testing.T) {
				got, detail := exemplified(plan, rule, ex)
				settle(t, rule.ID+" "+ex.Name, detail == "" && got == ex.Expect, got == "unknown", fmt.Sprintf("got %s, want %s; %s", got, ex.Expect, detail))
			})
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
