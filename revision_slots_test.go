package main

import (
	"fmt"
	"strings"
	"testing"
)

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
