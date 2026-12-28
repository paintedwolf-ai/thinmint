package main

import (
	"os"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestWrittenNumberTruth(t *testing.T) {
	for _, test := range []struct {
		expr   string
		always bool
	}{
		{"0.5", true}, {"-0.5", true}, {"+3", true},
		{"-0", false}, {"+0.0", false}, {"-0.0", false},
		{"-amount", false}, {"+amount", false}, {"-Price()", false},
		{"read() or -1", true},
		{"read() == 2 if flag else -2", true},
		{"read() == (2 if flag else -2)", false},
	} {
		t.Run(test.expr, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"price.py":      "def read():\n    return -2\n\nclass Price:\n    def __neg__(self):\n        return 0\n",
				"test_price.py": "from price import Price, read\n\ndef test_price():\n    amount = 3\n    flag = False\n    assert " + test.expr + "\n",
			})
			if got := hasRule(r, "T405"); got != test.always {
				t.Fatalf("T405 = %v, want %v", got, test.always)
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T405" && (f.Witness == nil || f.Witness.Type != "source_span" || f.Span.Line != 6) {
						t.Fatalf("missing assertion evidence: %+v", f)
					}
				}
			}
		})
	}
	t.Run("signed expected value", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"price.go":      "package price\nfunc Read() float64 { return -0.5 }",
			"price_test.go": "package price\nimport \"testing\"\nfunc TestPrice(t *testing.T) { if Read() != -0.5 { t.Fatal() } }",
		})
		if hasRule(r, "T405") {
			t.Fatal("comparison against the signed expected value can fail")
		}
	})
}

// Storing a caller-owned list makes the engine enter the method.
const priceReader = `class Reader:
    def amount(self, items):
        self.items = items
        return 3

    def quote(self, items):
        self.items = items
        return {"ready": 3}

def ordinary():
    return 3
`

const readPrice = `from price import Reader, ordinary

def test_price():
    items = []
    obj = Reader()
`

func TestReturnedNumbersAreNotWrittenLiterals(t *testing.T) {
	for _, expr := range []string{"obj.amount(items)", "-obj.amount(items)", "+obj.amount(items)", "obj.quote(items)['ready']"} {
		t.Run(expr, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{
				"price.py":      priceReader,
				"test_price.py": readPrice + "    assert " + expr + "\n",
			})
			if hasRule(r, "T405") {
				t.Fatal("the condition depends on the return value")
			}
		})
	}
}

func TestRC14CollectionLiteralTruthiness(t *testing.T) {
	pySrc := `def test_nonempty_list():
    assert [1]

def test_concrete_with_splat():
    items = compute()
    assert [1, *items]

def test_nonempty_tuple():
    assert (1,)

def test_empty_list():
    assert []

def test_comment_only_list():
    assert [
        # still empty
    ]

def test_splat_only_list():
    items = compute()
    assert [*items]

def test_splat_only_tuple():
    items = compute()
    assert (*items,)
`
	jsSrc := `import assert from 'node:assert';
import { test } from 'vitest';

test('js spread array is always truthy', () => {
  const items = compute();
  assert.ok([...items]);
});
`
	dir := initIdentityRepo(t, map[string]string{
		"test_collection_truth.py": pySrc,
		"collection_truth.test.ts": jsSrc,
	})

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	testgit.IsolateProcess(t)

	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{"T405"}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Tests != 8 {
		t.Fatalf("discovered %d tests, want 8", rep.Run.Tests)
	}
	requireAnalyzedSurfaces(t, rep.Run.Languages, "ts")

	got := map[string]bool{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T405" {
				got[g.Test] = true
			}
		}
	}

	for _, pos := range []string{
		"test_nonempty_list",
		"test_concrete_with_splat",
		"test_nonempty_tuple",
		"js spread array is always truthy",
	} {
		if !got[pos] {
			t.Errorf("positive %s did not report T405 (got=%v)", pos, got)
		}
	}
	for _, ctrl := range []string{
		"test_empty_list",
		"test_comment_only_list",
		"test_splat_only_list",
		"test_splat_only_tuple",
	} {
		if got[ctrl] {
			t.Errorf("control %s unexpectedly reported T405", ctrl)
		}
	}
}

func TestCollectionAdvice(t *testing.T) {
	files := map[string]string{
		"product.py": "def status():\n    return 42\n",
		"test_status.py": `import unittest
from product import status

def test_pair():
    assert (status() == 42, "wrong status")

def test_condition():
    assert status() == 42, "wrong status"

def test_set():
    assert {status() == 42}

def test_values():
    assert (1, 2, 3)

class TestStatus(unittest.TestCase):
    def test_list(self):
        self.assertTrue([1, True], [1.0, 1])

    def test_keyword(self):
        self.assertTrue(expr=(status() == 42, "wrong status"))

    def test_separate(self):
        self.assertTrue(status() == 42, "wrong status")
`,
		"status_test.go": `package sample

import "testing"

func TestConstant(t *testing.T) {
	if 1 != 1 {
		t.Fatal("unequal")
	}
}
`,
	}
	report := scanRevisionExact(t, files, files, engine.Options{Severity: "low", Rules: []string{"T405"}, Workers: 1})
	if len(report.Run.Errors) > 0 || report.Run.Truncated != 0 {
		t.Fatalf("scan errors %v, truncations %d", report.Run.Errors, report.Run.Truncated)
	}
	if report.Run.Tests != 8 || report.Run.Checks != 8 {
		t.Fatalf("got %d tests, %d checks", report.Run.Tests, report.Run.Checks)
	}
	const collection = "collection_literal"
	want := map[string]string{
		"test_pair":    collection,
		"test_set":     collection,
		"test_values":  collection,
		"test_list":    collection,
		"test_keyword": collection,
		"TestConstant": "default",
	}
	for _, g := range report.Groups {
		variant, ok := want[g.Test]
		if !ok || g.Incomplete || len(g.Findings) != 1 {
			t.Errorf("unexpected group for %s, incomplete=%t findings=%d", g.Test, g.Incomplete, len(g.Findings))
			continue
		}
		delete(want, g.Test)
		f := g.Findings[0]
		if f.AdviceVariant != variant || f.Recommendation == "" {
			t.Errorf("%s: got advice %q, want %q", g.Test, f.AdviceVariant, variant)
		}
		if variant == collection && (f.Witness == nil || f.Witness.Cause != collection) {
			t.Errorf("%s: unexpected witness %+v", g.Test, f.Witness)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing findings for %v", want)
	}
}

func TestNumericComparisonClaims(t *testing.T) {
	for _, tc := range []struct {
		expr             string
		passes, constant bool
	}{
		{"Equal(t, 1, 1.0)", false, false},
		{"Equal(t, 1e0, 1)", false, false},
		{"Equal(t, -1, -1.0)", false, false},
		{"Equal(t, 'a', 97)", false, false},
		{"NotEqual(t, 1, 1.0)", true, true},
		{"Equal(t, 1.0, 1.0)", true, true},
		{"Equal(t, 1, 2)", false, false},
		{"True(t, 1 == 1.0)", true, true},
		{"False(t, 1 == 1.0)", false, false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			const path = "numbers_test.go"
			src := "package numbers\nimport (\"testing\"; \"github.com/stretchr/testify/require\")\nfunc TestMatch(t *testing.T){require." + tc.expr + "}\n"
			d := lowerSingleTest(t, path, src)
			if len(d.Checks) != 1 || len(d.Paths) == 0 {
				t.Fatal("expected one modeled comparison")
			}
			for _, p := range d.Paths {
				if p.Unknown || d.IsPathSuccessful(p) != tc.passes {
					t.Fatalf("expected success %v, got %+v", tc.passes, p)
				}
			}
			r := lossScan(t, nil, map[string]string{path: src})
			if hasRule(r, "T405") != tc.constant {
				t.Fatalf("expected constant success %v, got %+v", tc.constant, r.Groups)
			}
		})
	}
	for _, expr := range []string{"Equal(t, 1, 1i)", "True(t, 1 == 1i)", "Equal(t,int(1),float64(1))"} {
		r := lossScan(t, nil, map[string]string{"num_test.go": "package n\nimport (\"testing\";\"github.com/stretchr/testify/require\")\nfunc TestNumbers(t *testing.T){require." + expr + "}\n"})
		if r.Run.Tests != 1 || hasRule(r, "T405") {
			t.Errorf("%s is not a constant success", expr)
		}
	}
	for expr, want := range map[string]bool{"1 == 1.0": true, "1 != 1.0": false, "1 == 1j": false} {
		r := lossScan(t, nil, map[string]string{"test_num.py": "def test_num(): assert " + expr + "\n"})
		if r.Run.Tests != 1 || hasRule(r, "T405") != want {
			t.Errorf("%s: expected constant success %v", expr, want)
		}
	}
}

func TestImaginaryValueBesidePresenceCheck(t *testing.T) {
	for _, value := range []string{"2", "2j", "1+2j"} {
		for check, want := range map[string]bool{"is not None": true, "== 'tag'": false} {
			r := lossScan(t, nil, map[string]string{
				"prod.py":        "def root(x): return " + value + "\ndef label(x): return 'tag'\n",
				"test_values.py": "from prod import root, label\ndef test_values():\n    assert root(-4) == " + value + "\n    assert label(1) " + check + "\n",
			})
			found := false
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T703" {
						if f.Witness.CallName != "label" {
							t.Errorf("%s: wrong presence subject %s", value, f.Witness.CallName)
						}
						found = true
					}
				}
			}
			if found != want {
				t.Errorf("%s beside %s: expected presence claim %v", value, check, want)
			}
		}
	}
}

func TestStrictVerdict(t *testing.T) {
	for _, comparison := range []struct{ pkg, expr string }{
		{"reflect", "reflect.DeepEqual(1, 1.0)"},
		{"github.com/google/go-cmp/cmp", "cmp.Equal(1, 1.0)"},
		{"github.com/google/go-cmp/cmp", "cmp.Diff(1, 1.0) == \"\""},
	} {
		for _, tc := range []struct {
			body   string
			passes bool
		}{
			{"if !(" + comparison.expr + ") { t.Fatal() }", false},
			{"if " + comparison.expr + " { t.Fatal() }", true},
			{"require.True(t, " + comparison.expr + ")", false},
			{"require.False(t, " + comparison.expr + ")", true},
		} {
			const path = "verdict_test.go"
			imports := "\"testing\"; \"" + comparison.pkg + "\""
			if strings.HasPrefix(tc.body, "require.") {
				imports += "; \"github.com/stretchr/testify/require\""
			}
			src := "package v\nimport (" + imports + ")\nfunc TestMatch(t *testing.T){" + tc.body + "}\n"
			d := lowerSingleTest(t, path, src)
			if len(d.Paths) == 0 {
				t.Fatal("missing path")
			}
			for _, p := range d.Paths {
				if p.Unknown || d.IsPathSuccessful(p) != tc.passes {
					t.Errorf("%s expected success %v, got %+v", tc.body, tc.passes, p)
				}
			}
			if !tc.passes && hasRule(lossScan(t, nil, map[string]string{path: src}), "T405") {
				t.Errorf("%s cannot pass", tc.body)
			}
		}
	}
}

func TestNumericOperandsInChanges(t *testing.T) {
	for _, pair := range []struct{ kind, result, other string }{
		{"complex128", "2i", "3i"},
		{"float64", "2.5", "3.5"},
		{"float64", "2.5", "-3.5"},
		{"int", "4", "1+2"},
	} {
		for _, subject := range []string{"x", "value(2)"} {
			files := func(before bool) map[string]string {
				result, other := strings.ReplaceAll(pair.result, "i", "j"), strings.ReplaceAll(pair.other, "i", "j")
				goCheck := "func TestValue(t *testing.T) { x := value(1); if x != " + pair.result + " { t.Fatal() }; "
				pyCheck := "def test_value():\n    x = value(1)\n    assert x == " + result + "\n"
				if before {
					goCheck += "if " + subject + " == " + pair.other + " { t.Fatal() }"
					pyCheck += "    assert " + subject + " != " + other + "\n"
				}
				return map[string]string{
					"value.go":      "package v\nfunc value(n int) " + pair.kind + " { if n == 1 { return " + pair.result + " }; return 9 }\n",
					"value_test.go": "package v\nimport \"testing\"\n" + goCheck + "}\n",
					"value.py":      "def value(n): return " + result + " if n == 1 else 9\n",
					"test_value.py": "from value import value\n" + pyCheck,
				}
			}
			r := scanRevisions(t, files(true), files(false), "T504")
			got := map[string]bool{}
			for _, g := range r.Groups {
				got[g.Test] = true
			}
			for _, name := range []string{"TestValue", "test_value"} {
				if r.Run.Tests != 2 || got[name] != (subject != "x") {
					t.Errorf("%s checking %s against %s: %v", name, subject, pair.other, got)
				}
			}
		}
	}
	for _, arg := range []string{"2j", "2.5", "x"} {
		files := func(check string) map[string]string {
			return map[string]string{
				"prod.py":      "def bump(n): return n+1\n",
				"test_bump.py": "from prod import bump\nfrom external import verify\ndef test_value():\n    x = bump(1)\n    verify(" + arg + ")\n    assert x " + check + "\n",
			}
		}
		r := scanRevisions(t, files("== 2"), files("> 0"), "T501")
		if hasRule(r, "T501") != (arg != "x") {
			t.Errorf("verify(%s) should block replay only with the result", arg)
		}
	}
}

func TestConstantEvidenceFollowsOperator(t *testing.T) {
	files := map[string]string{
		"comparison_test.go": `package example
import ("testing"; "github.com/stretchr/testify/require")
func TestPlain(t *testing.T) { require.NotEqual(t, 1, 1.0) }
func TestWords(t *testing.T) { require.NotEqual(t, 1, 1.0, "a or b") }
func TestSymbols(t *testing.T) { require.NotEqual(t, 1, 1.0, "a || b") }
func TestEqual(t *testing.T) { require.NotEqual(t, 1, 1, "a || b") }
`,
		"test_logic.py": `def test_plain():
    assert False or True

def test_wrapped():
    assert (False or
            True), "a and b"

def test_computed():
    assert False or False, "a || b"
`,
	}
	report := scanRevisionExact(t, files, files, engine.Options{Severity: "low", Rules: []string{"T405"}, Workers: 1})
	if len(report.Run.Errors) != 0 || report.Run.Tests != 7 || report.Run.Checks != 7 {
		t.Fatalf("unexpected run %+v", report.Run)
	}
	want := map[string]string{
		"TestPlain": "constant_condition", "TestWords": "constant_condition", "TestSymbols": "constant_condition",
		"test_plain": "disjunction", "test_wrapped": "disjunction",
	}
	for _, g := range report.Groups {
		cause, ok := want[g.Test]
		if !ok || len(g.Findings) != 1 {
			t.Errorf("unexpected findings for %s: %+v", g.Test, g.Findings)
			continue
		}
		delete(want, g.Test)
		f := g.Findings[0]
		if f.AdviceVariant != cause || f.Witness == nil || f.Witness.Cause != cause {
			t.Errorf("%s: want %s, got advice %q, witness %+v", g.Test, cause, f.AdviceVariant, f.Witness)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing findings for %v", want)
	}
}

// An instance or its class can define truth. A reference to the method
// itself is still truthy even when calling it would return false.
func TestObjectTruthConversion(t *testing.T) {
	const setup = `class Meta(type):
    def __bool__(cls):
        return False

class Base(metaclass=Meta):
    def __len__(self):
        return 0

def predicate():
    return False

class TestCondition(Base):
    def ready(case):
        return False

    def test_condition(case):
        def local_predicate():
            return False
        assert `
	for _, tc := range []struct {
		expr   string
		always bool
	}{
		{"case", false}, {"Base()", false}, {"TestCondition", false},
		{"case.ready", true}, {"case.ready()", false},
		// A module-level function can itself be part of the public API.
		{"predicate", false}, {"predicate()", false},
		{"local_predicate", true}, {"local_predicate()", false},
		{"(lambda: False)", true}, {"(lambda: False)()", false},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			r := lossScan(t, nil, map[string]string{"test_objects.py": setup + tc.expr + "\n"})
			if len(r.Diagnostics) != 1 || r.Diagnostics[0].Checks != 1 {
				t.Fatalf("expected one test with one check, got %+v", r.Diagnostics)
			}
			if hasRule(r, "T405") != tc.always {
				t.Fatalf("expected always truthy %v, got %+v", tc.always, r.Groups)
			}
			for _, g := range r.Groups {
				for _, f := range g.Findings {
					if f.Rule.ID == "T405" && (f.Witness == nil || f.Witness.Cause != "always_truthy" || f.AdviceVariant != "default") {
						t.Fatalf("expected evidence of truth alone, got %+v", f)
					}
				}
			}
		})
	}
}

func TestCollectionTruthBySurface(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			files := map[string]string{
				"truth.test." + ext: `import assert from 'node:assert'
import { test } from 'vitest'
test('empty', () => { assert.ok([]) })
test('spread', () => { const items = compute(); assert.ok([...items]) })
test('object', () => { assert.ok({}) })
test('length', () => { const items = compute(); assert.ok([...items].length) })
test('direct', () => { const items = compute(); assert.ok(items) })
test('negative', () => { assert.ok(![]) })`,
			}
			stageFixture(t, nil, files)
			r := scanCurrent(t, engine.Options{Rules: []string{"T405"}, Diagnostics: true, Workers: 1})
			requireSingleChecks(t, r, map[string]int{ext: 6})
			want := map[string]bool{"empty": true, "spread": true, "object": true}
			for _, g := range r.Groups {
				if !want[g.Test] || len(g.Findings) != 1 {
					t.Errorf("%s: unexpected collection findings %v", g.Test, g.Findings)
					continue
				}
				f := g.Findings[0]
				if f.Witness == nil || f.Witness.Cause != "collection_literal" {
					t.Errorf("%s: wrong collection evidence %+v", g.Test, f.Witness)
				}
				if g.Test == "spread" {
					if !g.Incomplete || f.AdviceVariant != "" || f.Recommendation != "" {
						t.Error("the opaque spread must leave advice open")
					}
				} else if g.Incomplete || f.AdviceVariant != "collection_literal" {
					t.Errorf("%s: missing grounded collection advice", g.Test)
				}
				delete(want, g.Test)
			}
			if len(want) != 0 {
				t.Errorf("missing collection claims %v", want)
			}
		})
	}
}
