package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestResultSliceBoundaries(t *testing.T) {
	files := map[string]string{
		"go.mod": "module example.test/demo\n",
		"guard/check.go": `package guard
import "testing"
func OK(tb testing.TB, e error) {tb.Helper(); if e!=nil {tb.Fatal(e)}}`,
		"text.go": `package demo
func format(s string) (string, error) { return s + "!", nil }
func validate() error { return nil }
func items() []int { return []int{1} }`,
		"text_test.go": `package demo
import (
	"strings"
	"testing"

	"example.test/demo/guard"
)
func TestFragments(t *testing.T) {
 text,err:=format("red")
 guard.OK(t,err)
 if !strings.Contains(text,"red")||!strings.Contains(text,"re"){t.Fatal()}
}
func TestExact(t *testing.T) {
 text,err:=format("red")
 guard.OK(t,err)
 if !strings.Contains(text,"red")||text!="green: red"{t.Fatal()}
}
func TestSeparate(t *testing.T){
 text,err:=format("red")
 guard.OK(t,err)
 if !strings.Contains(text,"red"){t.Fatal()}
}
func TestComplement(t *testing.T){
 if err:=validate(); err!=nil {guard.OK(t,err)}
}
func TestUnrelated(t *testing.T){
 if before:=validate(); before==nil {guard.OK(t,validate())}
}
func TestAppend(t *testing.T){
 for _,x:=range append(items(),5,6){if x<0 {t.Fatal()}}
}
`,
		"lib.py": "def twice(x):\n    return x*2\n",
		"test_trace.py": `from lib import twice
def test_guard():
    result=twice(1)
    if result:
        assert 1==1
def test_expected():
    result=twice(1)
    assert 2==result
def test_alias():
    a=1
    result=twice(a)
    copy=result
    assert copy==2
def test_discard():
    a=1
    result=twice(a)
    assert a==1
def test_opaque():
    result=twice(1)
    assert unknown()==2
`,
	}
	scanRevisions(t, files, files)
	plan := bundledPlanForTests(t)
	r, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	units := map[string][]string{}
	for _, d := range r.Diagnostics {
		units[d.Test] = rulesFor(r, d.Test)
	}
	for name, expect := range map[string]string{
		"TestFragments": "T307", "TestExact": "!T307", "TestSeparate": "T307", "TestComplement": "!T622", "TestUnrelated": "T622", "TestAppend": "!T621",
		"test_guard": "!T614", "test_expected": "!T614", "test_alias": "!T614", "test_discard": "T614", "test_opaque": "!T614",
	} {
		hits, ok := units[name]
		if !ok {
			t.Errorf("missing declaration %s", name)
			continue
		}
		for _, rule := range strings.Fields(expect) {
			id, negative := strings.CutPrefix(rule, "!")
			if slices.Contains(hits, id) == negative {
				t.Errorf("%s: want %s, got %v", name, rule, hits)
			}
		}
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if g.Test == "TestFragments" && f.Rule.ID == "T307" {
				if f.Witness == nil || f.Witness.Value != "red" {
					t.Fatalf("invalid replay: %+v", f.Witness)
				}
			}
		}
	}
}
