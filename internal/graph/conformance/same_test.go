package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func runSingleExample(t *testing.T, plan *query.Plan, rule query.Rule, surface, name, expect string, files map[string]string) {
	t.Helper()
	sub := *plan
	rule.Examples = []query.Example{{Name: name, Surface: surface, Expect: expect, Files: files}}
	sub.Rules = []query.Rule{rule}
	rep, err := engine.TestRuleExamples(&sub, engine.Options{
		Front: func(files map[string]string) (map[string][]*graph.Test, error) {
			r, err := readCore(files)
			if err != nil {
				return nil, err
			}
			return r.tests, nil
		},
	})
	if err != nil {
		t.Fatalf("%s/%s: %v", rule.ID, name, err)
	}
	if rep.Total != 1 || rep.Passed != 1 || len(rep.Failures) > 0 {
		detail := ""
		if len(rep.Failures) > 0 {
			f := rep.Failures[0]
			detail = f.Got + " != " + f.Expect + " (" + f.Detail + ")"
		}
		t.Errorf("%s/%s: total=%d passed=%d failures=%d %s", rule.ID, name, rep.Total, rep.Passed, len(rep.Failures), detail)
	}
}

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

	if len(plan.Rules) != 2 || plan.Rules[0].ID != "SAME_POS" || plan.Rules[1].ID != "SAME_NEG" {
		t.Fatalf("unexpected probe rules: %+v", plan.Rules)
	}

	cases := []struct {
		name, surface    string
		files            map[string]string
		wantPos, wantNeg string
	}{
		// (a) Unchanged
		{
			name: "py_unchanged_alias", surface: "py",
			files:   python("class Prod:\n    def __init__(self):\n        self.state = \"init\"\ndef test_a():\n    prod = Prod()\n    a = prod.state\n    b = a\n    assert a == b\n"),
			wantPos: "match", wantNeg: "clear",
		},
		{
			name: "py_unchanged_reread", surface: "py",
			files:   python("class Prod:\n    def __init__(self):\n        self.state = \"init\"\ndef test_a():\n    prod = Prod()\n    before = prod.state\n    assert prod.state == before\n"),
			wantPos: "match", wantNeg: "clear",
		},

		// (b) Definite reassignment / definite replacement
		{
			name: "py_definite_replace", surface: "py",
			files:   python("class Prod:\n    def __init__(self):\n        self.state = \"init\"\ndef test_a():\n    prod = Prod()\n    before = prod.state\n    prod.state = \"other\"\n    assert prod.state == before\n"),
			wantPos: "clear", wantNeg: "match",
		},
		{
			name: "py_definite_replace_both_branches", surface: "py",
			files:   python("class Prod:\n    def __init__(self):\n        self.state = \"init\"\ndef test_a(flag):\n    prod = Prod()\n    before = prod.state\n    if flag:\n        prod.state = \"a\"\n    else:\n        prod.state = \"b\"\n    assert prod.state == before\n"),
			wantPos: "unknown", wantNeg: "match",
		},
		{
			name: "py_definite_replace_then_call", surface: "py",
			files:   python("class Prod:\n    def __init__(self):\n        self.state = \"init\"\ndef test_a():\n    prod = Prod()\n    before = prod.state\n    prod.state = \"other\"\n    repair(prod)\n    assert prod.state == before\n"),
			wantPos: "unknown", wantNeg: "match",
		},
		{
			name: "py_definite_distinct_transform", surface: "py",
			files:   python("def compute():\n    return \"ok\"\ndef transform(x):\n    return x + \"!\"\ndef test_a():\n    orig = compute()\n    changed = transform(orig)\n    assert changed == orig\n"),
			wantPos: "clear", wantNeg: "match",
		},
		{
			name: "go_definite_replace", surface: "go",
			files:   golang("import \"testing\"\ntype Prod struct{ State string }\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tbefore := prod.State\n\tprod.State = \"other\"\n\tif prod.State != before {\n\t\tt.Fatal()\n\t}\n}\n"),
			wantPos: "clear", wantNeg: "match",
		},

		// (c) Possible reassignment (MayStillBe linear chain)
		{
			name: "py_possible_member", surface: "py",
			files:   python("def test_a(prod):\n    before = prod.state\n    repair(prod)\n    assert prod.state == before\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "py_possible_global", surface: "py",
			files:   python("state = 0\ndef bump():\n    global state\n    state = 1\ndef test_a():\n    before = state\n    repair()\n    assert state == before\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},

		// (d) Independent uncertain writes sharing a predecessor
		{
			name: "py_sibling_was", surface: "py",
			files:   python("def test_a(prod, flag):\n    a = prod.state\n    b = prod.state\n    if flag:\n        repair1(prod)\n        a = prod.state\n    else:\n        repair2(prod)\n        b = prod.state\n    assert a == b\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "go_sibling_was", surface: "go",
			files:   golang("import \"testing\"\ntype Prod struct{ State int }\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tflag := given()\n\ta := prod.State\n\tb := prod.State\n\tif flag {\n\t\trepair1(prod)\n\t\ta = prod.State\n\t} else {\n\t\trepair2(prod)\n\t\tb = prod.State\n\t}\n\tif a != b {\n\t\tt.Fatal()\n\t}\n}\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "py_diamond_join_member", surface: "py",
			files:   python("def test_a(prod, flag):\n    before = prod.state\n    if flag:\n        repair1(prod)\n        _ = prod.state\n    else:\n        repair2(prod)\n        _ = prod.state\n    assert prod.state == before\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "go_diamond_join_member", surface: "go",
			files:   golang("import \"testing\"\ntype Prod struct{ State int }\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tflag := given()\n\tbefore := prod.State\n\tif flag {\n\t\trepair1(prod)\n\t\t_ = prod.State\n\t} else {\n\t\trepair2(prod)\n\t\t_ = prod.State\n\t}\n\tif prod.State != before {\n\t\tt.Fatal()\n\t}\n}\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "py_diamond_join_global", surface: "py",
			files:   python("state = 0\ndef bump():\n    global state\n    state = 1\ndef test_a(flag):\n    before = state\n    if flag:\n        repair1()\n    else:\n        repair2()\n    assert state == before\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
		{
			name: "py_one_branch_replace", surface: "py",
			files:   python("def test_a(prod, flag):\n    before = prod.state\n    if flag:\n        prod.state = \"other\"\n    assert prod.state == before\n"),
			wantPos: "unknown", wantNeg: "unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, rule := range plan.Rules {
				want := tc.wantPos
				if rule.ID == "SAME_NEG" {
					want = tc.wantNeg
				}
				runSingleExample(t, plan, rule, tc.surface, tc.name+"_"+rule.ID, want, tc.files)
			}
		})
	}
}

func TestSameRealRulesT404AndT406(t *testing.T) {
	plan := pairPlan(t)
	findRule := func(id string) query.Rule {
		i := slices.IndexFunc(plan.Rules, func(r query.Rule) bool { return r.ID == id })
		if i < 0 {
			t.Fatalf("rule %s not found", id)
		}
		return plan.Rules[i]
	}
	t404, t406 := findRule("T404"), findRule("T406")

	// Typed text values satisfy value.reflexive, so T404/T406 exercise same directly:
	// unchanged aliases match, definite replacement clears, and sibling-Was / diamond-join
	// uncertain writes abstain (unknown) instead of firing or clearing as distinct.
	if len(plan.Rules) != 2 || plan.Rules[0].ID != "SAME_POS" || plan.Rules[1].ID != "SAME_NEG" {
		t.Fatalf("unexpected probe rules: %+v", plan.Rules)
	}

	cases := []struct {
		name, surface string
		files         map[string]string
		want404       string
		want406       string
	}{
		{
			name: "go_unchanged_alias", surface: "go",
			files: map[string]string{
				"go.mod":       "module example.com/shop\n\ngo 1.22\n",
				"prod.go":      "package shop\nfunc compute() string { return \"ok\" }\n",
				"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T) {\n\ta := compute()\n\tb := a\n\tif a != b {\n\t\tt.Fatal()\n\t}\n}\n",
			},
			want404: "match", want406: "match",
		},
		{
			name: "go_definite_replace", surface: "go",
			files: map[string]string{
				"go.mod":       "module example.com/shop\n\ngo 1.22\n",
				"prod.go":      "package shop\ntype Prod struct{ State string }\nfunc newProd() *Prod { return &Prod{State: \"init\"} }\n",
				"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tbefore := prod.State\n\tprod.State = \"other\"\n\tif prod.State != before {\n\t\tt.Fatal()\n\t}\n}\n",
			},
			want404: "clear", want406: "clear",
		},
		{
			name: "go_sibling_was", surface: "go",
			files: map[string]string{
				"go.mod":       "module example.com/shop\n\ngo 1.22\n",
				"prod.go":      "package shop\ntype Prod struct{ State string }\nfunc newProd() *Prod { return &Prod{State: \"init\"} }\n",
				"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tflag := given()\n\ta := prod.State\n\tb := prod.State\n\tif flag {\n\t\trepair1(prod)\n\t\ta = prod.State\n\t} else {\n\t\trepair2(prod)\n\t\tb = prod.State\n\t}\n\tif a != b {\n\t\tt.Fatal()\n\t}\n}\n",
			},
			want404: "unknown", want406: "unknown",
		},
		{
			name: "go_diamond_join", surface: "go",
			files: map[string]string{
				"go.mod":       "module example.com/shop\n\ngo 1.22\n",
				"prod.go":      "package shop\ntype Prod struct{ State string }\nfunc newProd() *Prod { return &Prod{State: \"init\"} }\n",
				"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T) {\n\tprod := newProd()\n\tflag := given()\n\tbefore := prod.State\n\tif flag {\n\t\trepair1(prod)\n\t\t_ = prod.State\n\t} else {\n\t\trepair2(prod)\n\t\t_ = prod.State\n\t}\n\tif prod.State != before {\n\t\tt.Fatal()\n\t}\n}\n",
			},
			want404: "unknown", want406: "unknown",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runSingleExample(t, plan, t404, tc.surface, tc.name+"_T404", tc.want404, tc.files)
			runSingleExample(t, plan, t406, tc.surface, tc.name+"_T406", tc.want406, tc.files)
		})
	}
}
