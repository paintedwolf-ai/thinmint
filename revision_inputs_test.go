package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestRevisionReceiverAndInputs(t *testing.T) {
	deep := func(n int) string { return strings.Repeat("add(", 18) + fmt.Sprint(n) + strings.Repeat(")", 18) }
	files := func(edited bool) map[string]string {
		g := "package p\nimport \"testing\"\n"
		p := "from lib import Quote,Cell,add,apply,total,fill,count,fill_all\n"
		trial := func(name, goBody, pyBody, check string) {
			if !edited {
				check = "x==2"
			}
			g += fmt.Sprintf("func Test%s(t *testing.T){\n%s\nif !(%s){t.Fatal()}\n}\n", name, goBody, check)
			p += fmt.Sprintf("def test_%s():\n    %s\n    assert %s\n", name, strings.ReplaceAll(pyBody, "\n", "\n    "), check)
		}
		n := 2
		write := ""
		if edited {
			n = 3
			write = "\nq.units=4"
		}
		trial("SameReceiver", "q:=quote(2)\nx:=q.total()", "q=Cell(2)\nx=q.total()", "x>0")
		trial("OtherReceiver", fmt.Sprintf("q:=quote(%d)\nx:=q.total()", n), fmt.Sprintf("q=Cell(%d)\nx=q.total()", n), "x>0")
		trial("SameInput", "x:="+deep(2), "x="+deep(2), "x>0")
		trial("OtherInput", "x:="+deep(n), "x="+deep(n), "x>0")
		trial("Capture", fmt.Sprintf("n:=%d\nx:=apply(func(r int)int{return r+n})", n-1), fmt.Sprintf("n=%d\nx=apply(lambda r:r+n)", n-1), "x>0")
		change, fill, list := "", "", ""
		if edited {
			change = "q.add(5)\n"
			fill = "fill(q,5)\n"
			list = "fill_all([q],5)\n"
		}
		trial("WriteInput", "q:=&Quote{2}\n"+change+"x:=total(q)", "q=Quote(2)\n"+change+"x=total(q)", "x>0")
		trial("PossibleWrite", "q:=&Quote{2}\n"+fill+"x:=total(q)", "q=Quote(2)\n"+fill+"x=total(q)", "x>0")
		goList := strings.ReplaceAll(list, "[q]", "[]*Quote{q}")
		trial("ListWrite", "q:=&Quote{2}\n"+goList+"x:=total(q)", "q=Quote(2)\n"+list+"x=total(q)", "x>0")
		trial("MixedWrite", "q:=&Quote{2}\n"+fill+"x:=count(q)", "q=Quote(2)\n"+fill+"x=count(q)", "x>0")
		if edited {
			g += "func TestBoth(t *testing.T){q:=&Quote{2};x:=both(q);if x<=0{t.Fatal()}}\n"
		} else {
			g += "func TestBoth(t *testing.T){q:=&Quote{2};x:=both(q);if x!=2{t.Fatal()}}\n"
		}
		g += "func TestCounter(t *testing.T){q:=&Quote{2};x:=count(q);"
		if edited {
			g += "if x<=0{t.Fatal()}}\n"
		} else {
			g += "if x!=2{t.Fatal()}}\n"
		}
		const goCall = "q:=quote(2)\nx:=q.two()"
		const pyCall = "q=Quote(2)\nx=q.two()"
		trial("Repeat", goCall, pyCall, "x==q.two()")
		trial("WriteOther", goCall+"\nr:=&Quote{2}\nr.add(5)", pyCall+"\nr=Quote(2)\nr.add(5)", "x==q.two()")
		trial("AfterWrite", goCall+write, pyCall+write, "x==q.two()")
		trial("Separate", goCall+"\nr:=quote(3)\n_ = r", pyCall+"\nr=Quote(3)", "x==r.two()")
		return map[string]string{
			"lib.go": `package p
type Quote struct { units int }
func quote(n int) Quote {return Quote{n}}
func (q Quote) total() int {return q.units}
func (q *Quote) add(n int) {q.units+=n}
func fill(q *Quote,n int){if q==nil{q=&Quote{}};q.units=n}
var calls int
func both(q *Quote) int {calls++; n:=q.units; q.units++; return n}
func count(q *Quote) int {calls++; return q.units}
func fill_all(q []*Quote,n int) {q[0].units=n}
func total(q *Quote) int {return q.units}
func (q Quote) two() int { return 2 }
func add(n int) int{return n}
func apply(cb func(int)int) int{return cb(1)}
`,
			"lib.py": `class Quote:
    def __init__(self,n): self.units=n
    def add(self,n): self.units+=n
    def two(self): return 2

class Cell(int):
    def total(self): return int(self)

def fill(q,n):
    if q is None: q=Quote(0)
    q.units=n
calls=0
def count(q):
    global calls
    calls+=1
    return q.units
def fill_all(quotes,n): quotes[0].units=n
def total(q): return q.units
def add(n): return n
def apply(cb): return cb(1)
`,
			"lib_test.go": g,
			"test_lib.py": p,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T501", "T651")
	expected := map[string]string{"TestCounter": "T501"}
	for _, prefix := range []string{"Test", "test_"} {
		expected[prefix+"SameReceiver"] = "T501"
		expected[prefix+"SameInput"] = "T501"
		expected[prefix+"WriteOther"] = "T651"
		expected[prefix+"Repeat"] = "T651"
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if expected[g.Test] != f.Rule.ID {
				t.Errorf("unexpected %s in %s: %s", f.Rule.ID, g.Test, f.Evidence)
			}
			delete(expected, g.Test)
		}
	}
	if len(expected) > 0 {
		t.Errorf("missing claims %v", expected)
	}
}

func TestRevisionSlots(t *testing.T) {
	files := func(after bool) map[string]string {
		g := "package p\nimport \"testing\"\n"
		p := "from lib import Box, size\n"
		for _, c := range []struct{ name, source, left, old, now string }{
			{"Direct", "q.total()", "x", "4", "x>0"},
			{"Receiver", "q.parts()", "_,x", "4", "x>0"},
			{"Changed", "q.parts()", "_,x", "4", "x>0"},
			{"Position", "size()", "l,w,h", "3", "h>0"},
			{"Renamed", "size()", "l,w,h", "3", "w>0"},
			{"Repeated", "size()", "l,w,h", "3", "w==z"},
			{"Peer", "size()", "l,w,h", "3", "w==h"},
			{"Other", "size()", "l,w,h", "3", "w==z"},
			{"Separate", "q.dims()", "l,w,h", "3", "w==z"},
		} {
			subject, extras, more := "x", "", ""
			if c.left == "l,w,h" {
				subject, extras = "w", "_=l;_=w;_=h;"
			}
			n, check := 2, subject+"=="+c.old
			if after {
				check = c.now
				switch c.name {
				case "Changed":
					n = 3
				case "Renamed":
					c.left, extras = "_,w,h", "_=h;"
				case "Repeated":
					more = "_,z,_:=size();"
				case "Other":
					more = "_,_,z:=size();"
				case "Separate":
					more = "r:=Box(2);_,z,_:=r.dims();"
				}
			}
			g += fmt.Sprintf("func Test%s(t *testing.T){q:=Box(%d);_=q;%s:=%s;%s%sif !(%s){t.Fatal()}}\n", c.name, n, c.left, c.source, extras, more, check)
			p += fmt.Sprintf("def test_%s():\n    q=Box(%d)\n    %s=%s\n    %sassert %s\n", c.name, n, c.left, c.source, strings.ReplaceAll(more, ":=", "="), check)
		}
		return map[string]string{
			"lib.go": `package p
type Box int
func(q Box) total()int{return 2*int(q)}
func(q Box) parts()(int,int){return 1,2*int(q)}
func(q Box) dims()(int,int,int){return 1,3,3}
func size()(int,int,int){return 1,3,3}
`,
			"lib.py": `class Box(int):
    def total(self): return 2*int(self)
    def parts(self): return 1,2*int(self)
    def dims(self): return 1,3,3
def size(): return 1,3,3
`,
			"lib_test.go": g,
			"test_lib.py": p,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T501", "T651")
	want := map[string]string{"TestDirect": "T501", "test_Direct": "T501", "TestReceiver": "T501", "TestRenamed": "T501", "TestRepeated": "T651"}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != want[g.Test] || f.Witness == nil {
				t.Errorf("%s unexpected %s: %s", g.Test, f.Rule.ID, f.Evidence)
			}
			delete(want, g.Test)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
}

func TestRemovedCheckAfterResultRename(t *testing.T) {
	files := func(first, second string, keep bool) map[string]string {
		check := ""
		if keep {
			check = "if scale(3) != 6 { t.Fatal() }"
		}
		return map[string]string{
			"dims.go": `package dims
func bounds(n int) (int,int) { return n,n+1 }
func scale(n int) int { return n*2 }
`,
			"dims_test.go": fmt.Sprintf(`package dims
import "testing"
func TestBounds(t *testing.T) {
    %s, %s := bounds(4)
    if %s != 4 { t.Fatal() }
    if %s != 5 { t.Fatal() }
    %s
}
`, first, second, first, second, check),
		}
	}
	for _, tc := range []struct {
		first, second string
		keep          bool
	}{
		{"low", "high", false},
		{"high", "low", false},
		{"high", "low", true},
	} {
		r := scanRevisions(t, files("low", "high", true), files(tc.first, tc.second, tc.keep), "T504")
		if tc.keep {
			if hasRule(r, "T504") {
				t.Fatal("renaming both results did not remove a check")
			}
			continue
		}
		if len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 || !hasRelatedSpan(&r.Groups[0].Findings[0], "dims_test.go", 7) {
			t.Errorf("%s, %s: expected only the removed scale check, got %v", tc.first, tc.second, r.Groups)
		}
	}
}
