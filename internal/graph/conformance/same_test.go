package conformance_test

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSameThreeValuedConformance(t *testing.T) {
	plan, err := query.Compile([]query.Source{{
		Name: "same_conformance.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
- id: SAME_POS
  title: same positive
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [same, c.subject, c.expected]
  witness: source_span
  risk: probe
  advice: probe
- id: SAME_NEG
  title: same negated
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [same, c.subject, c.expected]
  witness: source_span
  risk: probe
  advice: probe
`),
	}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}

	front := func(files map[string]string) (map[string][]*graph.Test, error) {
		r, err := readCore(files)
		if err != nil {
			return nil, err
		}
		return r.tests, nil
	}

	for _, tc := range []struct {
		name, surface    string
		files            map[string]string
		wantPos, wantNeg string
	}{
		{
			name: "py_unchanged", surface: "py",
			files:   python("class Prod:\n    def __init__(self):\n        self.state = \"init\"\ndef test_a():\n    prod = Prod()\n    before = prod.state\n    assert prod.state == before\n"),
			wantPos: "match", wantNeg: "clear",
		},
		{
			name: "py_definite_replace", surface: "py",
			files:   python("class Prod:\n    def __init__(self):\n        self.state = \"init\"\ndef test_a():\n    prod = Prod()\n    before = prod.state\n    prod.state = \"other\"\n    assert prod.state == before\n"),
			wantPos: "clear", wantNeg: "match",
		},
		{
			name: "py_sibling_was", surface: "py",
			files:   python("def test_a(prod, flag):\n    a = prod.state\n    b = prod.state\n    if flag:\n        repair1(prod)\n        a = prod.state\n    else:\n        repair2(prod)\n        b = prod.state\n    assert a == b\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "py_diamond_join", surface: "py",
			files:   python("def test_a(prod, flag):\n    before = prod.state\n    if flag:\n        repair1(prod)\n        _ = prod.state\n    else:\n        repair2(prod)\n        _ = prod.state\n    assert prod.state == before\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "go_definite_replace", surface: "go",
			files:   golang("import \"testing\"\ntype Prod struct{ State string }\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tbefore := prod.State\n\tprod.State = \"other\"\n\tif prod.State != before {\n\t\tt.Fatal()\n\t}\n}\n"),
			wantPos: "clear", wantNeg: "match",
		},
		{
			name: "go_sibling_was", surface: "go",
			files:   golang("import \"testing\"\ntype Prod struct{ State int }\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tflag := given()\n\ta := prod.State\n\tb := prod.State\n\tif flag {\n\t\trepair1(prod)\n\t\ta = prod.State\n\t} else {\n\t\trepair2(prod)\n\t\tb = prod.State\n\t}\n\tif a != b {\n\t\tt.Fatal()\n\t}\n}\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, rule := range plan.Rules {
				want := tc.wantPos
				if rule.ID == "SAME_NEG" {
					want = tc.wantNeg
				}
				sub := *plan
				r := rule
				r.Examples = []query.Example{{Name: tc.name + "_" + rule.ID, Surface: tc.surface, Expect: want, Files: tc.files}}
				sub.Rules = []query.Rule{r}
				rep, err := engine.TestRuleExamples(&sub, engine.Options{Front: front})
				if err != nil {
					t.Fatalf("%s: %v", rule.ID, err)
				}
				if len(rep.Failures) > 0 {
					t.Errorf("%s: got %s, want %s (%s)", rule.ID, rep.Failures[0].Got, want, rep.Failures[0].Detail)
				}
			}
		})
	}
}
