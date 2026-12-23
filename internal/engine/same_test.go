package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	glower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func lowerTest(t *testing.T, path, source string) (*arena, *graph.Test) {
	t.Helper()
	surface, ok := language.ForPath(path)
	if !ok {
		t.Fatalf("no surface for %s", path)
	}
	tree, err := syntax.Parse(path, surface, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Losses()) > 0 {
		t.Fatalf("parse losses for %s", path)
	}
	set := frameworks.Builtin()
	l := glower.New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
	tests, _, err := l.File(tree)
	if err != nil || len(tests) != 1 {
		t.Fatalf("%d tests, err=%v", len(tests), err)
	}
	a := newArena()
	a.wrap(tests[0])
	return a, tests[0]
}

const sameProbeRules = `schema: thinmint.rules/v1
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
`

func TestSameFactThreeValuedAndComposition(t *testing.T) {
	plan, err := query.Compile([]query.Source{{Name: "same_probe.yaml", Data: []byte(sameProbeRules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		path      string
		src       string
		wantTruth query.Truth
	}{
		// (a) Unchanged
		{
			name:      "unchanged_alias_py",
			path:      "test_a.py",
			src:       "def test_a(prod):\n    a = prod.state\n    b = a\n    assert a == b\n",
			wantTruth: query.True,
		},
		{
			name:      "unchanged_member_reread_py",
			path:      "test_a.py",
			src:       "def test_a(prod):\n    before = prod.state\n    assert prod.state == before\n",
			wantTruth: query.True,
		},

		// (b) Definite reassignment / definite replacement
		{
			name:      "definite_member_replacement_py",
			path:      "test_a.py",
			src:       "def test_a(prod):\n    before = prod.state\n    prod.state = \"other\"\n    assert prod.state == before\n",
			wantTruth: query.False,
		},
		{
			name: "definite_replacement_both_branches_py",
			path: "test_a.py",
			src: `def test_a(prod, flag):
    before = prod.state
    if flag:
        prod.state = "a"
    else:
        prod.state = "b"
    assert prod.state == before
`,
			wantTruth: query.False,
		},
		{
			name: "definite_replacement_then_uncertain_call_py",
			path: "test_a.py",
			src: `def test_a(prod):
    before = prod.state
    prod.state = "other"
    repair(prod)
    assert prod.state == before
`,
			wantTruth: query.False,
		},
		{
			name:      "definite_change_distinct_input_transform_py",
			path:      "test_a.py",
			src:       "def test_a():\n    orig = compute()\n    changed = transform(orig)\n    assert changed == orig\n",
			wantTruth: query.False,
		},
		{
			name: "definite_reassignment_go",
			path: "a_test.go",
			src: `package p
import "testing"
type Prod struct{ State string }
func TestA(t *testing.T) {
	prod := newProd()
	before := prod.State
	prod.State = "other"
	if prod.State != before {
		t.Fatal()
	}
}
`,
			wantTruth: query.False,
		},

		// (c) Possible reassignment (MayStillBe linear chain)
		{
			name:      "possible_member_reassignment_py",
			path:      "test_a.py",
			src:       "def test_a(prod):\n    before = prod.state\n    repair(prod)\n    assert prod.state == before\n",
			wantTruth: query.Unknown,
		},
		{
			name: "possible_global_reassignment_py",
			path: "test_a.py",
			src: `state = 0
def bump():
    global state
    state = 1
def test_a():
    before = state
    repair()
    assert state == before
`,
			wantTruth: query.Unknown,
		},

		// (d) Independent uncertain writes sharing a predecessor
		{
			name: "sibling_was_member_py",
			path: "test_a.py",
			src: `def test_a(prod, flag):
    a = prod.state
    b = prod.state
    if flag:
        repair1(prod)
        a = prod.state
    else:
        repair2(prod)
        b = prod.state
    assert a == b
`,
			wantTruth: query.Unknown,
		},
		{
			name: "sibling_was_member_go",
			path: "a_test.go",
			src: `package p
import "testing"
type Prod struct{ State int }
func TestA(t *testing.T) {
	prod := newProd()
	flag := given()
	a := prod.State
	b := prod.State
	if flag {
		repair1(prod)
		a = prod.State
	} else {
		repair2(prod)
		b = prod.State
	}
	if a != b {
		t.Fatal()
	}
}
`,
			wantTruth: query.Unknown,
		},
		{
			name: "diamond_join_member_py",
			path: "test_a.py",
			src: `def test_a(prod, flag):
    before = prod.state
    if flag:
        repair1(prod)
        _ = prod.state
    else:
        repair2(prod)
        _ = prod.state
    assert prod.state == before
`,
			wantTruth: query.Unknown,
		},
		{
			name: "diamond_join_member_go",
			path: "a_test.go",
			src: `package p
import "testing"
type Prod struct{ State int }
func TestA(t *testing.T) {
	prod := newProd()
	flag := given()
	before := prod.State
	if flag {
		repair1(prod)
		_ = prod.State
	} else {
		repair2(prod)
		_ = prod.State
	}
	if prod.State != before {
		t.Fatal()
	}
}
`,
			wantTruth: query.Unknown,
		},
		{
			name: "diamond_join_global_py",
			path: "test_a.py",
			src: `state = 0
def bump():
    global state
    state = 1
def test_a(flag):
    before = state
    if flag:
        repair1()
    else:
        repair2()
    assert state == before
`,
			wantTruth: query.Unknown,
		},
		{
			name: "one_branch_definite_replace_other_unchanged_py",
			path: "test_a.py",
			src: `def test_a(prod, flag):
    before = prod.state
    if flag:
        prod.state = "other"
    assert prod.state == before
`,
			wantTruth: query.Unknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, gt := lowerTest(t, tc.path, tc.src)
			if len(gt.Checks) != 1 {
				t.Fatalf("expected 1 check, got %d", len(gt.Checks))
			}
			cn := a.wrap(gt.Checks[0])
			if got := a.fact("same", []any{cn.Fields["subject"], cn.Fields["expected"]}); got != tc.wantTruth {
				t.Errorf("same(subject, expected) = %v, want %v", got, tc.wantTruth)
			}

			res := plan.Eval("test", map[string]any{"test": a.wrap(gt)}, a.fact)
			var pos, neg bool
			for _, m := range res.Matches {
				pos = pos || m.Rule.ID == "SAME_POS"
				neg = neg || m.Rule.ID == "SAME_NEG"
			}
			wantPos, wantNeg := tc.wantTruth == query.True, tc.wantTruth == query.False
			if pos != wantPos || neg != wantNeg {
				t.Errorf("query eval: pos=%v neg=%v, want pos=%v neg=%v", pos, neg, wantPos, wantNeg)
			}
		})
	}
}
