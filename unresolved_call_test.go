package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Production code that calls something outside the project leaves its call open.
// That does not make the test incomplete, but it can be why a rule stays silent.
func TestACallThatProductionCodeLeavesOpenIsNamedAsTheReason(t *testing.T) {
	rules := filepath.Join(t.TempDir(), "rules.yaml")
	if err := os.WriteFile(rules, []byte(`schema: thinmint.rules/v1
rules:
  - id: P911
    title: Any call of a test whose calls are all resolved
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.operations
      as: op
      where:
        all:
          - fact: [production, op]
          - fact: [calls_resolved, test]
    witness: source_span
    risk: Probe.
    advice: Probe.
`), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rules, false)
	if err != nil {
		t.Fatal(err)
	}
	const (
		goTest = "package shop\n\nimport \"testing\"\n\nfunc TestCharge(t *testing.T) {\n\tif charge(1) != 1 {\n\t\tt.Fatal()\n\t}\n}\n"
		pyTest = "from shop import charge\n\ndef test_charge():\n    assert charge(1) == 1\n"
	)
	for name, c := range map[string]struct {
		files  map[string]string
		target string
		line   int // of the call, or 0 if it is resolved
	}{
		"go open": {map[string]string{
			"go.mod":       "module example.com/shop\n",
			"shop.go":      "package shop\n\nimport \"example.org/ledger\"\n\nfunc charge(n int) int {\n\tledger.Post(n)\n\treturn n\n}\n",
			"shop_test.go": goTest,
		}, "shop_test.go::TestCharge", 6},
		"go resolved": {map[string]string{
			"go.mod":       "module example.com/shop\n",
			"shop.go":      "package shop\n\nfunc post(n int) int { return n }\n\nfunc charge(n int) int {\n\tpost(n)\n\treturn n\n}\n",
			"shop_test.go": goTest,
		}, "shop_test.go::TestCharge", 0},
		"python open": {map[string]string{
			"shop.py":      "import ledger\n\ndef charge(n):\n    ledger.post(n)\n    return n\n",
			"test_shop.py": pyTest,
		}, "test_shop.py::test_charge", 4},
		"python resolved": {map[string]string{
			"shop.py":      "def post(n):\n    return n\n\ndef charge(n):\n    post(n)\n    return n\n",
			"test_shop.py": pyTest,
		}, "test_shop.py::test_charge", 0},
	} {
		t.Run(name, func(t *testing.T) {
			initFactTestRepo(t, c.files)
			r, err := engine.Scan(plan, engine.Options{Severity: "low"})
			if err != nil {
				t.Fatal(err)
			}
			if r.Run.Tests != 1 || r.Run.Unresolved != 0 {
				t.Fatalf("%d of %d tests are incomplete, want 0 of 1: %+v", r.Run.Unresolved, r.Run.Tests, r.Run.Unknowns)
			}
			why, err := engine.ExplainRule(plan, engine.Options{}, "P911", c.target)
			if err != nil {
				t.Fatal(err)
			}
			facts, err := engine.InspectFacts(engine.Options{}, c.target, "Test", "calls_resolved")
			if err != nil {
				t.Fatal(err)
			}
			if len(why.Bindings) != 1 || len(facts.Entities) != 1 {
				t.Fatalf("%d calls and %d tests, want one of each", len(why.Bindings), len(facts.Entities))
			}
			binding, entity := why.Bindings[0], facts.Entities[0]
			if c.line == 0 {
				if binding.Truth != query.True || len(binding.Blocking)+len(why.Unknowns)+len(entity.Unknowns) != 0 {
					t.Errorf("resolved, but %s with reasons %+v, %+v and %+v", binding.Truth, binding.Blocking, why.Unknowns, entity.Unknowns)
				}
				return
			}
			if binding.Truth != query.Unknown {
				t.Errorf("the condition is %s, want unknown", binding.Truth)
			}
			for where, reasons := range map[string][]engine.UnknownEntry{"condition": binding.Blocking, "test": why.Unknowns, "fact": entity.Unknowns} {
				if len(reasons) != 1 || reasons[0].Call != "charge" || reasons[0].Span.Line != c.line || reasons[0].Reason == "" {
					t.Errorf("reasons of the %s are %+v, want the call of charge in line %d", where, reasons, c.line)
				}
			}
		})
	}
}

// A result that is handed to such a call may be checked there. The call is the
// reason why it is not known whether all uses of the result were seen.
func TestACallLeftOpenIsTheReasonForAResultItReceives(t *testing.T) {
	rules := filepath.Join(t.TempDir(), "rules.yaml")
	if err := os.WriteFile(rules, []byte(`schema: thinmint.rules/v1
rules:
  - id: P912
    title: A result of which every use is known
    scope: test
    severity: low
    claim: cannot_fail
    select: {from: test.operations, as: op, where: {fact: [observations_complete, op]}}
    witness: source_span
    risk: Probe.
    advice: Probe.
`), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(rules, false)
	if err != nil {
		t.Fatal(err)
	}
	const suite = "from shop import charge, total\n\ndef test_charge():\n    amount = total(1)\n    charge(amount)\n    assert amount == 1\n"
	for name, c := range map[string]struct {
		charge string
		want   query.Truth
	}{
		"open":     {"import ledger\n\ndef charge(n):\n    ledger.post(n)\n", query.Unknown},
		"resolved": {"def post(n):\n    return n\n\ndef charge(n):\n    post(n)\n", query.True},
	} {
		t.Run(name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{"shop.py": c.charge + "\ndef total(n):\n    return n\n", "test_shop.py": suite})
			why, err := engine.ExplainRule(plan, engine.Options{}, "P912", "test_shop.py::test_charge")
			if err != nil {
				t.Fatal(err)
			}
			seen := false
			for _, b := range why.Bindings {
				if b.Span.Line != 4 {
					continue
				}
				seen = true
				if b.Truth != c.want {
					t.Errorf("all uses of the result known: %s, want %s", b.Truth, c.want)
				}
				named := len(b.Blocking) == 1 && b.Blocking[0].Call == "charge" && b.Blocking[0].Span.Line == 5
				if named != (c.want == query.Unknown) || !named && len(b.Blocking) != 0 {
					t.Errorf("reasons are %+v", b.Blocking)
				}
			}
			if !seen {
				t.Fatalf("the call of total is missing in %+v", why.Bindings)
			}
		})
	}
}

// A name that nothing declares leaves the test incomplete, and the report names
// the place.
func TestAnUndeclaredNameIsNamedAsTheReason(t *testing.T) {
	const (
		goHead = "package shop\n\nimport \"testing\"\n\n"
		goTest = goHead + "func TestCharge(t *testing.T) {\n\tif charge(1) != 1 {\n\t\tt.Fatal()\n\t}\n}\n"
		pyTest = "def test_charge():\n    assert charge(1) == 1\n"
	)
	for name, c := range map[string]struct {
		files map[string]string
		path  string
		line  int // of the name, or 0 if it is declared
	}{
		"go undeclared":     {map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": goTest}, "shop_test.go", 6},
		"go declared":       {map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": goTest + "\nfunc charge(n int) int { return n }\n"}, "shop_test.go", 0},
		"python undeclared": {map[string]string{"test_shop.py": pyTest}, "test_shop.py", 2},
		"python declared":   {map[string]string{"test_shop.py": pyTest + "\ndef charge(n):\n    return n\n"}, "test_shop.py", 0},
	} {
		t.Run(name, func(t *testing.T) {
			initFactTestRepo(t, c.files)
			r, err := engine.Scan(bundledPlanForTests(t), engine.Options{Severity: "low", Diagnostics: true})
			if err != nil {
				t.Fatal(err)
			}
			d := requireSingleTest(t, name, r, true)
			if d.Unresolved != (c.line > 0) {
				t.Fatalf("incomplete is %v: %+v", d.Unresolved, d.Causes)
			}
			if c.line == 0 {
				return
			}
			if len(d.Causes) != 1 || d.Causes[0].Reason == "" || d.Causes[0].Site.Path != c.path || d.Causes[0].Site.Line != c.line {
				t.Errorf("the causes are %+v, want one at line %d of %s", d.Causes, c.line, c.path)
			}
		})
	}
}
