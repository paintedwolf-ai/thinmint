package main

import (
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestJointReplacementScope(t *testing.T) {
	files := map[string]string{}
	for _, name := range []string{"ok", "reject"} {
		files[name+".py"] = "def allowed(n):\n    return n!=0\n"
		body := "from " + name + " import allowed\n"
		for i := 1; i <= 10; i++ {
			n, want := i, "True"
			if name == "reject" && i == 10 {
				n, want = 0, "False"
			}
			body += fmt.Sprintf("def test_%d():\n    assert allowed(%d)==%s\n", i, n, want)
		}
		files["test_"+name+".py"] = body
	}
	files["views_test.go"] = `package sample
func TestViews(t *testing.T){
 data:=render()
 if !strings.Contains(string(data),"alpha"){t.Fatal()}
 if !strings.Contains(string(data),"beta"){t.Fatal()}
}
func TestWrite(t *testing.T){
 data:=render()
 if !strings.Contains(string(data),"alpha"){t.Fatal()}
 update(data)
 if !strings.Contains(string(data),"beta"){t.Fatal()}
}`
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Workers: 2, Severity: "low", Rules: []string{"T647", "T203"}})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			counts[f.Rule.ID]++
			if f.Rule.ID == "T647" && g.Declaration.Path != "test_ok.py" || f.Rule.ID == "T203" && g.Test != "TestViews" {
				t.Errorf("unsound replacement for %s", g.Test)
			}
		}
	}
	if counts["T647"] != 1 || counts["T203"] != 1 {
		t.Fatalf("joint replacements: %v", counts)
	}
}

func TestT650AdmitsComparisonPolarityAndControls(t *testing.T) {
	files := map[string]string{
		"test_t650.py": `def test_both_missing_pos(before, after):
    a = before.get("k")
    b = after.get("k")
    assert a == b

def test_both_missing_with_unrelated_assertion(before, after):
    a = before.get("k")
    b = after.get("k")
    assert 1 + 1 == 2
    assert a == b

def test_presence_control(before, after):
    a = before.get("k")
    b = after.get("k")
    assert a is not None
    assert a == b

def test_unresolved_helper_unknown(before, after):
    a = before.get("k")
    b = after.get("k")
    unknown_check(a)
    assert a == b
`,
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Rules: []string{"T650"}, Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 4 {
		t.Fatalf("expected 4 discovered tests, got %d", r.Run.Tests)
	}
	wantLines := map[string]int{
		"test_both_missing_pos":                      4,
		"test_both_missing_with_unrelated_assertion": 10,
	}
	seen := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T650" {
				continue
			}
			wantLine, ok := wantLines[g.Test]
			if !ok {
				t.Fatalf("unexpected T650 on %s: %+v", g.Test, f)
			}
			if f.Witness == nil || f.Witness.Type != "missing pair" || f.Witness.Value != "null = null" {
				t.Fatalf("%s: got witness %+v, want {missing pair \"null = null\"}", g.Test, f.Witness)
			}
			if f.Span.Path != "test_t650.py" || f.Span.Line != wantLine {
				t.Fatalf("%s: got span %s:%d, want test_t650.py:%d", g.Test, f.Span.Path, f.Span.Line, wantLine)
			}
			seen[g.Test]++
		}
	}
	for name := range wantLines {
		if seen[name] != 1 {
			t.Fatalf("expected 1 T650 finding on %s, got %d", name, seen[name])
		}
	}

	// Verify positive and negated polarity preserve Unknown on presence control and unresolved helper.
	const negProbe = `schema: thinmint.rules/v1
rules:
- id: NEG_BOTH_MISSING
  title: Negated both_missing
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [equality, item]
      - fact: [nullable_lookup, item.subject]
      - fact: [nullable_lookup, item.expected]
      - not:
          fact: [admits, item, both_missing]
  witness: typed_value
  risk: probe
  advice: probe
`
	negPlan, err := query.Compile([]query.Source{{Name: "neg_t650.yaml", Data: []byte(negProbe)}}, engine.Registry())
	if err != nil {
		t.Fatalf("compile neg probe: %v", err)
	}
	for _, tc := range []struct {
		plan *query.Plan
		rule string
		test string
		want query.Truth
	}{
		{p, "T650", "test_both_missing_pos", query.True},
		{p, "T650", "test_both_missing_with_unrelated_assertion", query.True},
		{p, "T650", "test_presence_control", query.Unknown},
		{p, "T650", "test_unresolved_helper_unknown", query.Unknown},
		{negPlan, "NEG_BOTH_MISSING", "test_both_missing_pos", query.False},
		{negPlan, "NEG_BOTH_MISSING", "test_presence_control", query.Unknown},
		{negPlan, "NEG_BOTH_MISSING", "test_unresolved_helper_unknown", query.Unknown},
	} {
		why, err := engine.ExplainRule(tc.plan, engine.Options{Workers: 1}, tc.rule, "test_t650.py::"+tc.test)
		if err != nil {
			t.Fatalf("ExplainRule(%s, %s): %v", tc.rule, tc.test, err)
		}
		if len(why.Bindings) == 0 {
			t.Fatalf("%s/%s: no bindings", tc.rule, tc.test)
		}
		got := why.Bindings[0].Truth
		for _, b := range why.Bindings[1:] {
			if b.Truth == query.True || (got == query.False && b.Truth == query.Unknown) {
				got = b.Truth
			}
		}
		if got != tc.want {
			t.Fatalf("%s/%s: got truth=%s (bindings=%+v), want %s", tc.rule, tc.test, got, why.Bindings, tc.want)
		}
	}
}

func TestT613AdmitsEffectPolarityAndControls(t *testing.T) {
	files := map[string]string{
		"prod.py": `def enable(obj):
    obj.active = True
    return True
`,
		"test_t613.py": `from prod import enable

def test_unchecked_write_pos(obj):
    res = enable(obj)
    assert res == True

def test_checked_write_control(obj):
    assert enable(obj) == True
    assert obj.active == True

def test_rejected_return_control(obj):
    assert enable(obj) == False

def test_unresolved_helper_unknown(obj):
    assert enable(obj) == True
    unknown_check(obj)
`,
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Rules: []string{"T613"}, Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 4 {
		t.Fatalf("expected 4 discovered tests, got %d", r.Run.Tests)
	}
	var hits int
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != "T613" {
				continue
			}
			if g.Test != "test_unchecked_write_pos" {
				t.Fatalf("unexpected T613 on %s: %+v", g.Test, f)
			}
			wantWitness := `omit write at line 2 and return bool "true"`
			if f.Witness == nil || f.Witness.Type != "omitted write" || f.Witness.Value != wantWitness {
				t.Fatalf("expected witness {omitted write %q} on T613, got %+v", wantWitness, f.Witness)
			}
			if f.Span.Path != "test_t613.py" || f.Span.Line != 4 {
				t.Fatalf("expected operation span test_t613.py:4, got %s:%d", f.Span.Path, f.Span.Line)
			}
			var hasWriteSpan, hasAssertSpan bool
			for _, rel := range f.Related {
				if rel.Path == "prod.py" && rel.Line == 2 {
					hasWriteSpan = true
				}
				if rel.Path == "test_t613.py" && rel.Line == 5 {
					hasAssertSpan = true
				}
			}
			if !hasWriteSpan || !hasAssertSpan {
				t.Fatalf("expected omitted write span prod.py:2 and assertion span test_t613.py:5 in Related, got %+v", f.Related)
			}
			hits++
		}
	}
	if hits != 1 {
		t.Fatalf("expected exactly 1 T613 finding, got %d", hits)
	}

	const negProbe = `schema: thinmint.rules/v1
rules:
- id: NEG_OMIT_WRITE
  title: Negated omit_write
  scope: test
  severity: low
  claim: admits
  select:
    from: test.operations
    as: item
    where:
      all:
      - fact: [production, item]
      - not:
          fact: [admits, item, omit_write]
  witness: effect_trace
  risk: probe
  advice: probe
`
	negPlan, err := query.Compile([]query.Source{{Name: "neg_t613.yaml", Data: []byte(negProbe)}}, engine.Registry())
	if err != nil {
		t.Fatalf("compile neg probe: %v", err)
	}
	for _, tc := range []struct {
		plan *query.Plan
		rule string
		test string
		want query.Truth
	}{
		{p, "T613", "test_unchecked_write_pos", query.True},
		{p, "T613", "test_checked_write_control", query.False},
		{p, "T613", "test_rejected_return_control", query.False},
		{p, "T613", "test_unresolved_helper_unknown", query.Unknown},
		{negPlan, "NEG_OMIT_WRITE", "test_unchecked_write_pos", query.False},
		{negPlan, "NEG_OMIT_WRITE", "test_rejected_return_control", query.True},
		{negPlan, "NEG_OMIT_WRITE", "test_unresolved_helper_unknown", query.Unknown},
	} {
		why, err := engine.ExplainRule(tc.plan, engine.Options{Workers: 1}, tc.rule, "test_t613.py::"+tc.test)
		if err != nil {
			t.Fatalf("ExplainRule(%s, %s): %v", tc.rule, tc.test, err)
		}
		if len(why.Bindings) == 0 {
			t.Fatalf("%s/%s: no bindings", tc.rule, tc.test)
		}
		got := why.Bindings[0].Truth
		for _, b := range why.Bindings[1:] {
			if b.Truth == query.True || (got == query.False && b.Truth == query.Unknown) {
				got = b.Truth
			}
		}
		if got != tc.want {
			t.Fatalf("%s/%s: got truth=%s (bindings=%+v), want %s", tc.rule, tc.test, got, why.Bindings, tc.want)
		}
	}
}
