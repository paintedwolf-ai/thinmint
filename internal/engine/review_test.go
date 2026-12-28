package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestReviewRespectsEvaluatedIdentity(t *testing.T) {
	a := newArena()
	x, y := &graph.Value{Kind: "call", Name: "read"}, &graph.Value{Kind: "call", Name: "read"}
	a.wrap(x)
	a.wrap(y)
	check := &graph.Check{Operands: []*graph.Value{x}}
	first := Finding{ID: "first", Binding: a.binding(check), Rule: query.Rule{ID: "Fragment", Risk: "missing item", Witness: "source_span"}}
	replay := first
	replay.ID = "replay"
	replay.Binding = a.binding(&constraintObservation{result: x})
	replay.Rule.ID = "Example"
	replay.Rule.Witness = "typed_value"
	independent := first
	independent.ID = "second"
	independent.Binding = a.binding(y)
	other := first
	other.ID = "third"
	other.Rule.Risk = "order"
	check.Controls = []*graph.Value{y}
	conditional := first
	conditional.ID = "guarded"
	conditional.Binding = a.binding(check)
	g := Group{Findings: []Finding{first, replay, independent, other, conditional}}
	rows := g.Reviews()
	if len(rows) != 4 || rows[0].ID != replay.ID || len(rows[0].Additional) != 1 || rows[0].Additional[0].ID != first.ID || g.Findings[0].ID != first.ID {
		t.Fatalf("lost distinct proof: %+v", rows)
	}
}

func TestRegionKindThreeValuedNegation(t *testing.T) {
	a := newArena()
	branch := &graph.Region{Kind: "branch"}
	body := &graph.Region{Kind: "body"}
	uncertain := &graph.Region{Kind: "body", MayBe: "branch"}

	if got := a.fact("region_kind", []any{a.wrap(branch), "branch"}); got != query.True {
		t.Fatalf("region_kind(branch, branch) = %v, want True", got)
	}
	if got := a.fact("region_kind", []any{a.wrap(body), "branch"}); got != query.False {
		t.Fatalf("region_kind(body, branch) = %v, want False", got)
	}
	if got := a.fact("region_kind", []any{a.wrap(uncertain), "branch"}); got != query.Unknown {
		t.Fatalf("region_kind(uncertain, branch) = %v, want Unknown", got)
	}

	plan, err := query.Compile([]query.Source{{
		Name: "region_kind_probe.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
- id: P_POS
  title: region_kind positive
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      exists:
        from: test.regions
        as: r
        where:
          fact: [region_kind, r, branch]
  witness: source_span
  risk: probe
  advice: probe
- id: P_NEG
  title: region_kind negated
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      exists:
        from: test.regions
        as: r
        where:
          not:
            fact: [region_kind, r, branch]
  witness: source_span
  risk: probe
  advice: probe
`),
	}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	evalOne := func(r *graph.Region) (pos, neg bool) {
		chk := &graph.Check{Kind: "truthy"}
		gt := &graph.Test{Checks: []*graph.Check{chk}, Regions: []*graph.Region{r}}
		ar := newArena()
		res := plan.Eval("test", map[string]any{"test": ar.wrap(gt)}, ar.fact)
		for _, m := range res.Matches {
			if m.Rule.ID == "P_POS" {
				pos = true
			}
			if m.Rule.ID == "P_NEG" {
				neg = true
			}
		}
		return pos, neg
	}
	if pos, neg := evalOne(branch); !pos || neg {
		t.Fatalf("branch: pos=%v neg=%v, want true/false", pos, neg)
	}
	if pos, neg := evalOne(body); pos || !neg {
		t.Fatalf("body: pos=%v neg=%v, want false/true", pos, neg)
	}
	if pos, neg := evalOne(uncertain); pos || neg {
		t.Fatalf("uncertain: pos=%v neg=%v, want false/false (abstain under both polarities)", pos, neg)
	}
}

func TestFactDiffShiftToZeroAndFilterIndependentAlignment(t *testing.T) {
	dir := t.TempDir()
	testgit.Run(t, dir, "init")
	files := map[string]string{
		"prod.py": `def op_a(x):
    return x + 1
def op_b(x):
    return x + 2
def op_c(x):
    return x + 3
def op_d(x):
    return x + 4
`,
		"test_align.py": `from prod import op_a, op_b, op_c, op_d

def test_shift0_left():
    a = op_a(1)
    b = op_b(2)
    assert a == 2
    assert b == 4

def test_shift0_right():
    b = op_b(2)
    assert b > 0

def test_unshifted_left():
    a = op_a(1)
    assert a == 2

def test_unshifted_right():
    a = op_a(1)
    assert a > 0

def test_reorder_left():
    a = op_a(1)
    b = op_b(2)
    c = op_c(3)
    assert a == 2
    assert b == 4
    assert c == 6

def test_reorder_right():
    a = op_a(1)
    b = op_b(2)
    c = op_c(3)
    assert (b + 1) > 0
    assert len([a]) == 1
    assert c == 6

def test_same_const_left():
    expected = 2
    a = op_a(1)
    b = op_b(2)
    assert a == expected
    assert b == 2

def test_same_const_right():
    expected = 2
    c = op_c(1)
    d = op_d(2)
    assert c == expected
    assert d == 2

def test_deep_wrap_left():
    a = op_a(1)
    b = op_b(2)
    assert a == 2
    assert b == 4

def test_deep_wrap_right():
    a = op_a(1)
    b = op_b(2)
    assert (((((((((b + 1) + 1) + 1) + 1) + 1) + 1) + 1) + 1) + 1) > 0
    assert (((((((((a + 1) + 1) + 1) + 1) + 1) + 1) + 1) + 1) + 1) > 0

def test_ambig_left():
    a = op_a(1)
    b = op_b(2)
    assert a == 2
    assert b == 4

def test_ambig_right():
    a = op_a(1)
    b = op_b(2)
    assert (a + b) > 0
    assert (a - b) > 0
`,
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	testgit.Run(t, dir, "add", ".")
	t.Chdir(dir)
	opts := Options{Frameworks: frameworks.Builtin(), Workers: 1}

	t.Run("shift to zero preserves right_index in JSON while unshifted omits it", func(t *testing.T) {
		shifted, err := InspectFactsDiff(opts, "test_align.py::test_shift0_left", "test_align.py::test_shift0_right", "Check", "check_kind")
		if err != nil {
			t.Fatal(err)
		}
		if len(shifted.Diffs) == 0 {
			t.Fatal("expected check_kind diffs on Check#1->#0")
		}
		sawZero := false
		for _, row := range shifted.Diffs {
			raw, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatal(err)
			}
			if row.Shifted && row.RightIndex != nil && *row.RightIndex == 0 {
				sawZero = true
				got, ok := obj["right_index"]
				if !ok || got != float64(0) {
					t.Errorf("shifted-to-0 JSON missing right_index=0: %s", string(raw))
				}
			}
		}
		if !sawZero {
			t.Fatalf("expected shifted Check#1->#0 row, got %+v", shifted.Diffs)
		}

		unshifted, err := InspectFactsDiff(opts, "test_align.py::test_unshifted_left", "test_align.py::test_unshifted_right", "Check", "check_kind")
		if err != nil {
			t.Fatal(err)
		}
		if len(unshifted.Diffs) == 0 {
			t.Fatal("expected unshifted check_kind diffs")
		}
		for _, row := range unshifted.Diffs {
			raw, err := json.Marshal(row)
			if err != nil {
				t.Fatal(err)
			}
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatal(err)
			}
			if _, ok := obj["right_index"]; ok {
				t.Errorf("unshifted JSON must omit right_index: %s", string(raw))
			}
			if _, ok := obj["shifted"]; ok {
				t.Errorf("unshifted JSON must omit shifted: %s", string(raw))
			}
		}
	})

	t.Run("narrow filter matches projected full alignment and enum diffs under reorder", func(t *testing.T) {
		full, err := InspectFactsDiff(opts, "test_align.py::test_reorder_left", "test_align.py::test_reorder_right", "", "")
		if err != nil {
			t.Fatal(err)
		}
		narrowCheck, err := InspectFactsDiff(opts, "test_align.py::test_reorder_left", "test_align.py::test_reorder_right", "Check", "check_kind")
		if err != nil {
			t.Fatal(err)
		}
		narrowVal, err := InspectFactsDiff(opts, "test_align.py::test_reorder_left", "test_align.py::test_reorder_right", "Value", "")
		if err != nil {
			t.Fatal(err)
		}
		var fullCheckAlign, fullValAlign []EntityAlignment
		for _, a := range full.Alignments {
			if a.Kind == "Check" {
				fullCheckAlign = append(fullCheckAlign, a)
			} else if a.Kind == "Value" {
				fullValAlign = append(fullValAlign, a)
			}
		}
		var fullCheckKindDiffs []FactDiffRow
		for _, d := range full.Diffs {
			if d.EntityKind == "Check" && d.Fact == "check_kind" {
				fullCheckKindDiffs = append(fullCheckKindDiffs, d)
			}
		}
		if len(fullCheckAlign) != 3 {
			t.Fatalf("expected all 3 checks aligned, got %+v", fullCheckAlign)
		}
		// Verify exact pair identity under reorder: A(0)->A(1), B(1)->B(0), C(2)->C(2).
		pairMap := map[int]int{}
		for _, a := range fullCheckAlign {
			pairMap[a.LeftIndex] = a.RightIndex
		}
		if pairMap[0] != 1 || pairMap[1] != 0 || pairMap[2] != 2 {
			t.Fatalf("wrong Check pair identity under reorder: got %v, want {0:1, 1:0, 2:2} (alignments=%+v)", pairMap, fullCheckAlign)
		}
		if !reflect.DeepEqual(narrowCheck.Alignments, fullCheckAlign) {
			t.Errorf("narrow Check alignments diverged from projected full:\nnarrow=%+v\nfull=%+v", narrowCheck.Alignments, fullCheckAlign)
		}
		if !reflect.DeepEqual(narrowCheck.Diffs, fullCheckKindDiffs) {
			t.Errorf("narrow check_kind diffs diverged from projected full:\nnarrow=%+v\nfull=%+v", narrowCheck.Diffs, fullCheckKindDiffs)
		}
		if !reflect.DeepEqual(narrowVal.Alignments, fullValAlign) {
			t.Errorf("narrow Value alignments diverged from projected full:\nnarrow=%+v\nfull=%+v", narrowVal.Alignments, fullValAlign)
		}
		sawShiftedEqFlip, sawShiftedRelFlip := false, false
		for _, d := range narrowCheck.Diffs {
			if strings.HasPrefix(d.Arg, "left:") || strings.HasPrefix(d.Arg, "right:") {
				t.Errorf("choice arg must not be side-qualified: %+v", d)
			}
			if d.EntityIndex == 1 && d.Shifted && d.RightIndex != nil && *d.RightIndex == 0 {
				if d.Arg == "equality" && d.Left == query.True && d.Right == query.False {
					sawShiftedEqFlip = true
				}
				if d.Arg == "relationship" && d.Left == query.False && d.Right == query.True {
					sawShiftedRelFlip = true
				}
			}
		}
		if !sawShiftedEqFlip || !sawShiftedRelFlip {
			t.Errorf("missing concrete shifted Check#1->#0 enum flip tuples: eq=%t rel=%t diffs=%+v", sawShiftedEqFlip, sawShiftedRelFlip, narrowCheck.Diffs)
		}
	})

	t.Run("deeply wrapped expression aligns without arbitrary depth cutoff", func(t *testing.T) {
		narrow, err := InspectFactsDiff(opts, "test_align.py::test_deep_wrap_left", "test_align.py::test_deep_wrap_right", "Check", "check_kind")
		if err != nil {
			t.Fatal(err)
		}
		pairMap := map[int]int{}
		for _, a := range narrow.Alignments {
			if a.Kind == "Check" {
				pairMap[a.LeftIndex] = a.RightIndex
			}
		}
		if pairMap[0] != 1 || pairMap[1] != 0 || len(pairMap) != 2 {
			t.Errorf("deeply wrapped expressions failed exact swapped alignment: got %v, want {0:1, 1:0}", pairMap)
		}
	})

	t.Run("ambiguous multi-target checks avoid arbitrary pairing", func(t *testing.T) {
		for _, tc := range []struct{ ent, fact string }{{"", ""}, {"Check", "check_kind"}} {
			diff, err := InspectFactsDiff(opts, "test_align.py::test_ambig_left", "test_align.py::test_ambig_right", tc.ent, tc.fact)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range diff.Alignments {
				if a.Kind == "Check" {
					t.Errorf("filter=(%q,%q): ambiguous multi-target checks must not arbitrarily pair: %+v", tc.ent, tc.fact, a)
				}
			}
		}
	})

	t.Run("many shared-subject checks keep one distinct unique match order-independent", func(t *testing.T) {
		const n = 20
		var ls, rs []EntityFacts
		for i := 0; i < n; i++ {
			ls = append(ls, EntityFacts{Kind: "Check", Index: i, alignTargets: []string{"Operation#0"}})
			rs = append(rs, EntityFacts{Kind: "Check", Index: i + 1, alignTargets: []string{"Operation#0"}})
		}
		ls = append(ls, EntityFacts{Kind: "Check", Index: n, alignTargets: []string{"Operation#1"}})
		rs = append([]EntityFacts{{Kind: "Check", Index: 0, alignTargets: []string{"Operation#1"}}}, rs...)
		aligned := map[string]string{"Operation#0": "Operation#0", "Operation#1": "Operation#1"}
		got := uniqueCheckTargetPairs(ls, rs, aligned)
		if len(got) != 1 || !got[[2]int{n, 0}] {
			t.Errorf("got unique pairs %v, want only {%d->0}", got, n)
		}
	})

	t.Run("different targets sharing named expected variable or constant do not align", func(t *testing.T) {
		for _, tc := range []struct{ ent, fact string }{{"", ""}, {"Check", "check_kind"}} {
			diff, err := InspectFactsDiff(opts, "test_align.py::test_same_const_left", "test_align.py::test_same_const_right", tc.ent, tc.fact)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range diff.Alignments {
				if a.Kind == "Check" {
					t.Errorf("filter=(%q,%q): unrelated checks sharing expected variable/constant must not align: %+v", tc.ent, tc.fact, a)
				}
			}
		}
	})
}
