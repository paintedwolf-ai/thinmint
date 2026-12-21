package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func observationPairs() []rulePair {
	return []rulePair{
		{"T670", "test_mixed.py", "", "def test_case():\n    assert parse(2)==4\n    assert 'alpha' in emit(2)\n", "def test_case():\n    assert parse(2)==4\n    assert emit(2)=='alpha'\n"},
		{"T671", "test_bound.py", "", "def test_case():\n    rows=fetch()\n    assert len(rows)<4\n", "def test_case():\n    rows=fetch()\n    assert len(rows)<4\n    assert len(rows)>0\n"},
	}
}

func TestIndependentResults(t *testing.T) {
	files := map[string]string{
		"bounds_test.go": `package p
func TestUpper(t *testing.T){xs:=fetch();if len(xs)>8{t.Fatal()}}
func TestMixed(t *testing.T){if version()!=2{t.Fatal()};s:=emit();if !strings.Contains(s,"red"){t.Fatal()}}
func TestContent(t *testing.T){s:=emit();if len([]rune(s))>8{t.Fatal()};if !strings.HasSuffix(s,"end"){t.Fatal()}}
func TestLower(t *testing.T){xs:=fetch();if len(xs)<1{t.Fatal()}}
func TestOnlyEmpty(t *testing.T){xs:=fetch();if len(xs)>0{t.Fatal()}}`,
		"test_bounds.py": `def test_upper():
    rows = fetch()
    assert len(rows) <= 3
def test_mixed():
    assert parse(blob) == expected
    s = emit()
    assert 'red' in s
    assert 'blue' not in s
def test_aliased():
    s = emit()
    alias = s
    assert 'red' in s
    assert parse(alias) == expected
def test_reverse():
    s = emit()
    assert 'red' in s
    assert expected == s
def test_negative():
    assert size(blob) == 2
    s = emit()
    assert 'red' in s
    assert 'red' not in s
def test_literal():
    assert len([1]) < 6
`,
		"bounds.rs": `#[test] fn upper(){let xs=fetch(); assert!(xs.len()<9);}
#[test] fn mixed(){assert_eq!(version(),2);let s=emit();assert!(s.contains("red"));}
#[test] fn lower(){let xs=fetch();assert!(xs.len()>0);}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["bounds.test."+ext] = `it("upper",()=>{const xs=fetch();expect(xs.length).toBeLessThan(4)})
 it("mixed",()=>{const x={...base,a:1};expect(parse(x).field).toEqual(x.field);expect(emit(x)).toContain("red")})
 it("sibling",()=>{const a=emit();expect(a.text).toContain("red");expect(a.code).toBe(1)})
 it("method",()=>{const a=emit();expect(a.getText()).toContain("red");expect(version()).toBe(1)})
 it("linked",()=>{const s=emit();expect(s).toContain("red");expect(JSON.parse(s).field).toEqual(1)})
 it("nonempty",()=>{const xs=fetch();expect(xs.length).toBeLessThan(4);expect(xs[0]).toBe(1)})
 it("both",()=>{const xs=fetch();expect(xs.length).toBeLessThan(4);expect(xs.length).toBeGreaterThan(0)})`
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Rules: []string{"T670", "T671"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			name := strings.ToLower(g.Test)
			if f.Witness == nil {
				t.Fatal("missing witness")
			}
			switch f.Rule.ID {
			case "T670":
				if !strings.HasSuffix(name, "mixed") || !strings.Contains(f.Witness.Value, "red") || strings.Contains(f.Witness.Value, "blue") {
					t.Errorf("%s %s unexpected fragment %+v", g.Language, g.Test, f.Witness)
				}
			case "T671":
				if !strings.HasSuffix(name, "upper") || f.Witness.Value != "0" {
					t.Errorf("%s %s unexpected size %+v", g.Language, g.Test, f.Witness)
				}
			}
			seen[g.Declaration.Path+f.Rule.ID]++
		}
	}
	for path := range files {
		for _, rule := range []string{"T670", "T671"} {
			if seen[path+rule] != 1 {
				t.Errorf("%s %s got %d", path, rule, seen[path+rule])
			}
		}
	}
}

func TestT671AdmitsPolarityAndControls(t *testing.T) {
	files := map[string]string{
		"test_t671.py": `def test_upper_admits():
    rows = fetch()
    assert len(rows) < 4

def test_two_len_calls_isolated_unknown():
    rows = fetch()
    assert len(rows) < 4
    assert len(rows) > 0

def test_shared_binding_rejects_zero():
    rows = fetch()
    n = len(rows)
    assert n < 4
    assert n > 0

def test_only_empty_rejects_one():
    rows = fetch()
    assert len(rows) <= 0

def test_literal_collection_unknown():
    assert len([1]) < 6

def test_unresolved_helper_unknown():
    rows = fetch()
    assert len(rows) < 4
    unknown_check(rows)
`,
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Rules: []string{"T671"}, Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 6 {
		t.Fatalf("expected 6 discovered tests, got %d", r.Run.Tests)
	}

	var hits []engine.Finding
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T671" {
				hits = append(hits, f)
				if g.Test != "test_upper_admits" {
					t.Fatalf("unexpected T671 on %s", g.Test)
				}
				if f.Witness == nil || f.Witness.Type != "number" || f.Witness.Value != "0" {
					t.Fatalf("expected number 0 witness on T671, got %+v", f.Witness)
				}
				if f.Span.Path != "test_t671.py" || f.Span.Line != 3 {
					t.Fatalf("expected decisive span test_t671.py:3, got %s:%d", f.Span.Path, f.Span.Line)
				}
			}
		}
	}
	if len(hits) != 1 {
		t.Fatalf("expected exactly 1 T671 finding, got %d", len(hits))
	}

	// Verify exact three-valued ExplainRule verdicts and decisive causes for T671 across all 6 cases.
	wantTruth := []struct {
		test       string
		want       query.Truth
		decisiveOp string
	}{
		{"test_upper_admits", query.True, ""},
		{"test_two_len_calls_isolated_unknown", query.Unknown, "isolated_result"},
		{"test_shared_binding_rejects_zero", query.False, "admits"},
		{"test_only_empty_rejects_one", query.False, "admits"},
		{"test_literal_collection_unknown", query.Unknown, "admits"},
		{"test_unresolved_helper_unknown", query.Unknown, "isolated_result"},
	}
	for _, tc := range wantTruth {
		why, err := engine.ExplainRule(p, engine.Options{Workers: 1}, "T671", "test_t671.py::"+tc.test)
		if err != nil {
			t.Fatalf("ExplainRule(T671, %s): %v", tc.test, err)
		}
		if len(why.Bindings) == 0 || why.Bindings[0].Truth != tc.want {
			t.Fatalf("%s: got bindings=%+v, want truth=%s", tc.test, why.Bindings, tc.want)
		}
		if tc.decisiveOp != "" {
			dec := why.Bindings[0].Decisive
			if dec == nil || dec.Op != tc.decisiveOp || dec.Truth != tc.want {
				t.Fatalf("%s: got decisive=%+v, want op=%s truth=%s", tc.test, dec, tc.decisiveOp, tc.want)
			}
		}
	}

	// Verify conjunction order independence: [admits zero, admits one] produces the exact
	// same typed numeric 0 witness and accompanying proof as [admits one, admits zero],
	// and a second bound excluding either 0 or 1 still clears the claim.
	const reversedRule = `schema: thinmint.rules/v1
rules:
- id: T671_REV
  title: Size bounds admit an empty result (reversed conjunction)
  scope: test
  severity: low
  claim: admits
  select:
    from: test.observations
    as: group
    where:
      all:
      - fact: [size, group.result]
      - fact: [isolated_result, group]
      - fact: [admits, group, zero]
      - fact: [admits, group, one]
  witness: typed_value
  risk: Both zero and one satisfy these size bounds.
  advice: Check an expected element.
`
	revPlan, err := query.Compile([]query.Source{{Name: "t671_rev.yaml", Data: []byte(reversedRule)}}, engine.Registry())
	if err != nil {
		t.Fatalf("compile reversed T671: %v", err)
	}
	revRep, err := engine.Scan(revPlan, engine.Options{Severity: "low", Workers: 1})
	if err != nil {
		t.Fatalf("scan reversed T671: %v", err)
	}
	var revHits []engine.Finding
	for _, g := range revRep.Groups {
		for _, f := range g.Findings {
			revHits = append(revHits, f)
			if g.Test != "test_upper_admits" {
				t.Fatalf("unexpected reversed T671 on %s", g.Test)
			}
			if f.Witness == nil || f.Witness.Type != "number" || f.Witness.Value != "0" {
				t.Fatalf("reversed conjunction witness = %+v, want {number 0}", f.Witness)
			}
			if f.Witness.Assumptions != hits[0].Witness.Assumptions {
				t.Fatalf("reversed conjunction assumptions mismatch:\n got: %q\nwant: %q", f.Witness.Assumptions, hits[0].Witness.Assumptions)
			}
		}
	}
	if len(revHits) != 1 {
		t.Fatalf("expected exactly 1 reversed T671 finding, got %d", len(revHits))
	}
}
