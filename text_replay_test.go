package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func textPairs() []rulePair {
	return []rulePair{
		{"T689", "test_edge.py", "", "def test_x():\n    assert normalize('old a').startswith('old')\n", "def test_x():\n    assert normalize('old a').startswith('new')\n"},
		{"T690", "test_order.py", "", "def test_x():\n    out=render()\n    assert 'red' in out\n    assert 'blue' in out\n", "def test_x():\n    out=render()\n    assert 'red' in out\n    assert 'blue' in out\n    assert out=='red blue'\n"},
		{"T691", "regex.test.js", "", `it("case",()=>{assert(value,/required/)})`, `it("case",()=>{assert(/required/.test(value))})`},
	}
}

func TestReplayText(t *testing.T) {
	files := map[string]string{
		"example_test.go": `package p
func TestBoundary(t *testing.T){if !strings.HasPrefix(convert("red blue"),"red"){t.Fatal()}}
`,
		"text.rs": `#[test] fn boundary(){assert!(convert("red blue").ends_with("blue"));}
 #[test] fn exact(){let s=convert("red blue");assert!(s.ends_with("blue"));assert_eq!(s,"blue");}`,
		"test_edges.py": `def test_boundary():
    assert convert('red blue').endswith('blue')
def test_alias():
    s=convert('red blue')
    alias=s
    assert s.startswith('red')
    assert alias=='red'
def test_not_edge():
    assert convert('red blue').startswith('blue',4)
`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["edge.test."+ext] = `it("boundary",()=>{assert(convert("red blue").startsWith("red"))})
 it("offset",()=>{assert(convert("red blue").startsWith("blue",4))})
 it("message",()=>{assert.ok(value,/required/)})
 it("checked",()=>{assert.ok(/required/.test(value))})`
	}
	counts := map[string]int{}
	builtin, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	scanRevisions(t, files, files)
	r, err := engine.Scan(builtin, engine.Options{Rules: []string{"T689", "T691"}, Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			name := strings.ToLower(g.Test)
			counts[g.Language+"/"+f.Rule.ID]++
			valid := f.Rule.ID == "T689" && strings.HasSuffix(name, "boundary") && f.Witness.Value == "red blue" || f.Rule.ID == "T691" && name == "message"
			if !valid {
				t.Errorf("unexpected %s %s %+v", name, f.Rule.ID, f.Witness)
			}
		}
	}
	for _, lang := range []string{"go", "rs", "py", "js", "ts", "tsx"} {
		if counts[lang+"/T689"] != 1 {
			t.Errorf("missing %s: %v", lang, counts)
		}
	}
	if counts["js/T691"]+counts["ts/T691"]+counts["tsx/T691"] != 3 {
		t.Error(counts)
	}
}

func TestT689AdmitsPolarityAndControls(t *testing.T) {
	files := map[string]string{
		"test_t689.py": `def test_echo_admits():
    s = convert(
        "red blue"
    )
    assert s.startswith("red")

def test_rejected_prefix():
    assert convert("red blue").startswith("green")

def test_second_check_rejects():
    s = convert("red blue")
    assert s.startswith("red")
    assert s == "red"

def test_dynamic_arg_unknown(raw):
    assert convert(raw).startswith("red")

def test_multi_arg_literal_prefix_clears(payload):
    assert format("ID:", payload).startswith("ID:")

def test_mixed_dynamic_rejected_clears(opt):
    assert convert("red blue", opt).startswith("green")

def test_unresolved_helper_unknown():
    s = convert("red blue")
    assert s.startswith("red")
    unknown_check(s)

def test_member_receiver_clears():
    assert "red blue".prop.startswith("red")
`,
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(p, engine.Options{Rules: []string{"T689"}, Severity: "low", Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if r.Run.Tests != 8 {
		t.Fatalf("expected 8 discovered tests, got %d", r.Run.Tests)
	}

	var hits []engine.Finding
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T689" {
				hits = append(hits, f)
				if g.Test != "test_echo_admits" {
					t.Fatalf("unexpected T689 on %s: %+v", g.Test, f)
				}
				if f.Witness == nil || f.Witness.Type != "text" || f.Witness.Value != "red blue" {
					t.Fatalf("expected text \"red blue\" witness on T689, got %+v", f.Witness)
				}
				if f.Span.Path != "test_t689.py" || f.Span.Line != 5 {
					t.Fatalf("expected decisive span test_t689.py:5, got %s:%d", f.Span.Path, f.Span.Line)
				}
				hasArgSpan := false
				for _, rel := range f.Related {
					if rel.Path == "test_t689.py" && rel.Line == 3 {
						hasArgSpan = true
						break
					}
				}
				if !hasArgSpan {
					t.Fatalf("expected echoed argument span test_t689.py:3 in Related, got %+v", f.Related)
				}
				if f.Witness.Assumptions == "" {
					t.Fatalf("expected non-empty witness assumptions on T689")
				}
			}
		}
	}
	if len(hits) != 1 {
		t.Fatalf("expected exactly 1 T689 finding, got %d", len(hits))
	}

	wantTruth := []struct {
		test       string
		want       query.Truth
		decisiveOp string
	}{
		{"test_echo_admits", query.True, ""},
		{"test_rejected_prefix", query.False, "admits"},
		{"test_second_check_rejects", query.False, "admits"},
		{"test_dynamic_arg_unknown", query.Unknown, "admits"},
		{"test_multi_arg_literal_prefix_clears", query.False, "compare"},
		{"test_mixed_dynamic_rejected_clears", query.False, "compare"},
		{"test_unresolved_helper_unknown", query.Unknown, "isolated_result"},
		{"test_member_receiver_clears", query.False, "compare"},
	}
	for _, tc := range wantTruth {
		why, err := engine.ExplainRule(p, engine.Options{Workers: 1}, "T689", "test_t689.py::"+tc.test)
		if err != nil {
			t.Fatalf("ExplainRule(T689, %s): %v", tc.test, err)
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
}
