package main

import (
	"slices"
	"testing"
)

func TestBypassRequiresTwoSuccessfulAlternatives(t *testing.T) {
	files := map[string]string{
		"branch_test.go": `package p
func TestCompare(t *testing.T){
 got:=render()
 if !matches(got,want){
  if detail==nil {t.Fatal()}
  t.Errorf("different")
 }
}
func TestOptional(t *testing.T){
 if enabled(3) {
  if render()!="ready" {t.Error()}
 }
}
func TestGuard(t *testing.T){
 if err:=run();err==nil {t.Fatal()} else if !strings.Contains(err.Error(),"missing"){t.Fatal()}
}
func TestOptionalMessage(t *testing.T){
 if err:=run();err!=nil {
  if !strings.Contains(err.Error(),"missing"){t.Fatal()}
 }
}
`,
		"render.go": "package p\nfunc render() string {return \"ready\"}\nfunc enabled(n int) bool {return n > 2}\n",
		"view.py":   "def render():\n    return 'ready'\n\ndef active(n):\n    return n > 2\n",
		"test_rows.py": `from view import active, render
def test_rows():
    for row in rows():
        if row.present:
            assert row.valid
def test_optional():
    if active(3):
        assert render() == "ready"
`,
	}
	r := scanRevisions(t, map[string]string{"README": "base"}, files, "T621", "T622")
	want := map[string][]string{"TestOptional": {"T622"}, "TestOptionalMessage": {"T622"}, "test_rows": {"T621"}, "test_optional": {"T622"}}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			ids := want[g.Test]
			i := slices.Index(ids, f.Rule.ID)
			if i < 0 {
				t.Errorf("unexpected %s in %s", f.Rule.ID, g.Test)
				continue
			}
			want[g.Test] = slices.Delete(ids, i, i+1)
		}
	}
	for name, ids := range want {
		if len(ids) > 0 {
			t.Errorf("missing %s %v", name, ids)
		}
	}
}
