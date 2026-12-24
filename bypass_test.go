package main

import (
	"slices"
	"testing"
)

func TestBypassRequiresTwoSuccessfulAlternatives(t *testing.T) {
	files := map[string]string{
		"render.go": `package p

import (
	"errors"
	"os"
)

var want = os.Getenv("WANT")
var detail error

func render() string { return os.Getenv("OUT") }

func matches(a, b string) bool { return a == b }

func run() error {
	if os.Getenv("OUT") == "" {
		return errors.New("missing")
	}
	return nil
}
`,
		"branch_test.go": `package p; import "testing"; import "strings"
func TestCompare(t *testing.T){
 got:=render()
 if !matches(got,want){
  if detail==nil {t.Fatal()}
  t.Errorf("different")
 }
}
func TestOptional(t *testing.T){
 got:=render()
 if got!="" {
  if !matches(got,want){t.Error()}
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
		"render.py": "def render():\n    return 'ok'\n",
		"test_rows.py": `import sys
from render import render
def test_rows():
    for row in sys.argv[1:]:
        if row:
            assert row == "ok"
def test_optional():
    actual = render()
    if actual:
        assert actual == expected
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
