package engine

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

const operandPolicy = `schema: thinmint.rules/v1
rules:
- id: Shape
  title: Check operand shape
  scope: test
  about: check
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where: %s
  witness: source_span
  risk: The check may lack an independent expected value.
  advice: Verify the comparison.
`

func TestCheckOperandCertainty(t *testing.T) {
	tests := index.New(nil, nil)
	for path, src := range map[string]string{
		"shape_test.go": `package shape
import ("testing";"fmt"; "github.com/stretchr/testify/assert")
func TestUnary(t *testing.T){assert.True(t,true)}
func TestBinary(t *testing.T){assert.Equal(t,1,1)}
func TestAlias(t *testing.T){x:=1;assert.Equal(t,x,1)}
func TestSelf(t *testing.T){x:=1;assert.Equal(t,x,x)}
func TestCopy(t *testing.T){x:=1;y:=x;assert.Equal(t,x,y)}
func TestOrder(t *testing.T){assert.ElementsMatch(t,[]int{1},[]int{1})}
func Example(){
fmt.Println(1)
// Output: 1
}
`,
		"test_shape.py": `from unittest import TestCase
class TestShape(TestCase):
    def test_unary(self): self.assertTrue(True)
    def test_binary(self): self.assertEqual(1,1)
    def test_alias(self):
        x=1
        self.assertEqual(x,1)
    def test_self(self):
        x=1
        self.assertEqual(x,x)
    def test_copy(self):
        x=1
        y=x
        self.assertEqual(x,y)
    def test_order(self): self.assertCountEqual([1],[1])
    def test_spread(self): self.assertTrue(*[True])
`,
	} {
		if err := tests.Add(path, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	// Unary literal, equal literals, equal via a variable, self, copy,
	// opaque comparison, and a check without explicit operands.
	expected := [][4]query.Truth{
		{query.True, query.False, query.True, query.False},
		{query.False, query.True, query.True, query.False},
		{query.False, query.True, query.False, query.False},
		{query.False, query.True, query.False, query.True},
		{query.False, query.True, query.False, query.False},
		{query.Unknown, query.Unknown, query.Unknown, query.Unknown},
		{query.Unknown, query.Unknown, query.Unknown, query.Unknown},
	}
	// A self-comparison and an assignment alias each use one distinct
	// graph value in two operand positions.
	distinct := []int{1, 2, 2, 1, 1, 0, 0}
	opposite := map[query.Truth]query.Truth{query.True: query.False, query.False: query.True, query.Unknown: query.Unknown}
	for _, path := range []string{"shape_test.go", "test_shape.py"} {
		declarations, readErr := tests.Open().Tests(path, graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(declarations) != len(expected) {
			t.Fatalf("%s: expected %d tests, got %d", path, len(expected), len(declarations))
		}
		for i, d := range declarations {
			a := newArena()
			root := fields{"test": a.wrap(d)}
			check := func(expr string, want query.Truth) {
				t.Helper()
				plan, err := query.Compile([]query.Source{{Name: "arity.yaml", Data: []byte(fmt.Sprintf(operandPolicy, expr))}}, Registry())
				if err != nil {
					t.Fatal(err)
				}
				trace, err := plan.TraceRule("Shape", "test", root, a.fact)
				if err != nil || len(trace.Bindings) != 1 || trace.Bindings[0].Truth != want {
					t.Fatalf("%s %s: want %s, got %+v (%v)", d.Name, expr, want, trace, err)
				}
			}
			for j, fact := range []string{"single_operand", "binary_operands", "direct_operands", "same_binding"} {
				yes := expected[i][j]
				if j < 2 {
					want := query.Unknown
					if distinct[i] != 0 {
						want = truth(distinct[i] == j+1)
					}
					check(fmt.Sprintf("{compare: [eq, {count: {from: c.operands, as: o, where: {fact: [same, o, o]}}}, %d]}", j+1), want)
				}
				check("{fact: ["+fact+", c]}", yes)
				check("{not: {fact: ["+fact+", c]}}", opposite[yes])
			}
		}
	}
}

func TestChainedDirectOperands(t *testing.T) {
	idx := index.New(nil, nil)
	const file = "test_chain.py"
	if err := idx.Add(file, []byte(`def test_pairs():
    label = "blue"
    assert label == "blue" == "blue" == label
`)); err != nil {
		t.Fatal(err)
	}
	tests, readErr := idx.Open().Tests(file, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(tests) != 1 || len(tests[0].Checks) != 3 {
		t.Fatalf("expected three comparison pairs: %+v", tests)
	}
	a := newArena()
	for i, want := range []query.Truth{query.False, query.True, query.False} {
		check := tests[0].Checks[i]
		if got := a.fact("direct_operands", []any{a.wrap(check)}); got != want {
			t.Errorf("comparison %d (%q): got %s, want %s", i, check.Original, got, want)
		}
	}
}

func TestTruthyObject(t *testing.T) {
	tests := index.New(nil, nil)
	for path, src := range map[string]string{
		"api.py": "def service(): return False\n",
		"test_api.py": `from api import service

def test_local():
    def callback(): return False
    assert callback

def test_export():
    assert service

def test_true():
    assert True

def test_false():
    assert False
`,
	} {
		if err := tests.Add(path, []byte(src)); err != nil {
			t.Fatal(err)
		}
	}
	given, err := tests.Open().Tests("test_api.py", graph.FileLimit)
	if err != nil || len(given) != 4 {
		t.Fatalf("found %d tests: %v", len(given), err)
	}
	src := fmt.Sprintf(operandPolicy, "{fact: [truthy_object, c.subject]}")
	p, err := query.Compile([]query.Source{{Name: "object.yaml", Data: []byte(src)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range given {
		a := newArena()
		trace, err := p.TraceRule("Shape", "test", fields{"test": a.wrap(d)}, a.fact)
		want := truth(d.Name == "test_local")
		if err != nil || len(trace.Bindings) != 1 || trace.Bindings[0].Truth != want {
			t.Errorf("%s: want %s, got %+v (%v)", d.Name, want, trace, err)
		}
	}
}

func TestConstantWitnessRequiresPassingCheck(t *testing.T) {
	const (
		object   = "{fact: [truthy_object, c.subject]}"
		constant = "{fact: [check_operator, c, constant]}"
		empty    = "{fact: [empty_value, c.expected]}"
	)
	for _, tc := range []struct{ where, operand, cause string }{
		{object, "callback", "always_truthy"},
		{object, "callback is callback", ""},
		{constant, "True", "boolean_literal"},
		{constant, "False", ""},
		{constant, "not False", "boolean_literal"},
		{constant, "not True", ""},
		{empty, "str(data).startswith('')", "empty_affix"},
		{empty, "not str(data).startswith('')", ""},
		{empty, "str(data).endswith('')", "empty_affix"},
		{empty, "not str(data).endswith('')", ""},
		{empty, "'' in [data]", ""},
	} {
		t.Run(tc.operand, func(t *testing.T) {
			a, d := traceTest(t, "test_api.py", "def test_check():\n    data = 1\n    def callback(): return False\n    assert "+tc.operand+"\n")
			checkConstantWitness(t, a, d, tc.where, tc.cause)
		})
	}
	for _, tc := range []struct{ where, check, cause string }{
		{object, "expect(fn).toBeTruthy()", "always_truthy"},
		{object, "expect(fn).not.toBeTruthy()", ""},
		{empty, "expect('abc').toContain('')", "empty_affix"},
		{empty, "expect('abc').not.toContain('')", ""},
	} {
		t.Run(tc.check, func(t *testing.T) {
			a, d := traceTest(t, "api.test.js", "import {test, expect} from 'vitest'; test('assertion', () => {const fn = () => false; "+tc.check+";});")
			checkConstantWitness(t, a, d, tc.where, tc.cause)
		})
	}
}

func checkConstantWitness(t *testing.T, a *arena, d *graph.Test, where, cause string) {
	t.Helper()
	src := fmt.Sprintf(operandPolicy, where)
	p, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(src)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	r := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
	g := &Group{Declaration: d.Span, Test: d.Name}
	res := p.Eval("test", fields{"test": a.wrap(d)}, a.fact)
	r.collect(g, a, res)
	if len(g.Findings) != 1 {
		t.Fatalf("expected one selected check, got %+v, gaps %v, evaluations %+v", g.Findings, d.Unknowns, res)
	}
	f := g.Findings[0]
	if f.Witness == nil || f.Witness.Cause != cause || cause == "" && f.Witness.Value != f.Evidence {
		t.Errorf("evidence %q, cause %q, got %+v", f.Evidence, cause, f.Witness)
	}
}

func TestParsedCheckLeafInputs(t *testing.T) {
	const web = "test('value',()=>{const x=%s, y=%s; expect(x).toBe(1); expect(y).toBe(1)})"
	const rust = "fn item<T>()->i32{0} #[test] fn values(){let x=%s; let y=%s; assert_eq!(x,0);assert_eq!(y,0);}"
	const slices = `package a
import ("testing";"github.com/stretchr/testify/assert")
func TestValues(t *testing.T){x,y:=%s,%s;assert.NotNil(t,x);assert.NotNil(t,y)}`
	for _, tc := range []struct {
		name, path, source, left, right string
		same                            bool
	}{
		{"typed slices", "item_test.go", slices, "[]int{}", "[]string{}", false},
		{"generic", "src/lib.rs", rust, "item::<u8>()", "item::<u16>()", false},
		{"plain", "item.test.ts", web, "item()", "item( )", true},
		{"types", "item.test.ts", web, "item<string>()", "item<number>()", false},
		{"owners", "item.test.js", web, "a.item()", "b.item()", false},
		{"construct", "item.test.tsx", web, "item()", "new item()", false},
		{"list", "item.test.tsx", web, "[]", "[ ]", true},
		{"forms", "item.test.js", web, "[]", "{}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, g := traceTest(t, tc.path, fmt.Sprintf(tc.source, tc.left, tc.right))
			if len(g.Checks) != 2 {
				t.Fatalf("expected two checks, got %d", len(g.Checks))
			}
			left, right := revisionCheckKey(g.Checks[0]), revisionCheckKey(g.Checks[1])
			if left == "" || right == "" || (left == right) != tc.same {
				t.Fatalf("operand keys %q and %q, want same=%t", left, right, tc.same)
			}
		})
	}
}

func TestParsedCheckConditions(t *testing.T) {
	const guard = "package a\nimport \"testing\"\nfunc TestValue(t *testing.T){n:=read(); %s if %s { t.Fatal() }}"
	const assertion = "def test_value():\n    n = read()\n    %s\n    assert %s\n"
	for _, tc := range []struct {
		path, template, edit, condition string
		parts                           int
	}{
		{"price_test.go", guard, "t.Log(n);", "!(n==3 || n==4)", 1},
		{"price_test.go", guard, "t.Log(n);", "!(n==3 && n==4)", 2},
		{"price_test.go", guard, "t.Log(n);", "n==3 || n==4", 2},
		{"test_price.py", assertion, "marker = 2", "not (n==3 and n==4)", 1},
		{"test_price.py", assertion, "marker = 2", "n>0 and not (n==3 and n==4 and n==5)", 2},
	} {
		t.Run(tc.condition, func(t *testing.T) {
			_, base := traceTest(t, tc.path, fmt.Sprintf(tc.template, "", tc.condition))
			_, next := traceTest(t, tc.path, fmt.Sprintf(tc.template, tc.edit, tc.condition))
			if len(base.Checks) != tc.parts || len(next.Checks) != tc.parts {
				t.Fatalf("expected %d checks, got %d then %d", tc.parts, len(base.Checks), len(next.Checks))
			}
			for i, c := range base.Checks {
				other := next.Checks[i]
				if c.Expr == "" || c.Expr != other.Expr || c.ExpressionHash == [32]byte{} || c.ExpressionHash != other.ExpressionHash {
					t.Errorf("unstable term %d: %q (%x), %q (%x)", i, c.Expr, c.ExpressionHash, other.Expr, other.ExpressionHash)
				}
				if tc.parts == 1 && c.Expr != tc.condition {
					t.Errorf("single check lost its source: %q", c.Expr)
				}
			}
		})
	}
}
