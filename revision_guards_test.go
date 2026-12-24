package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestReplacedGuards(t *testing.T) {
	files := func(after bool) map[string]string {
		g := "package p\nimport (\"testing\"; \"time\")\n"
		p := "from lib import area\nimport math\n"
		for _, name := range []string{"Replace", "Mixed", "Insert", "Retain", "Alias", "Same", "Other", "Fail", "Both", "Sole", "Open", "Caught", "Dead"} {
			a, b := "if area(3)!=6 {t.Fatal()}", "assert area(3)==6"
			goSetup, pySetup := "x:=area(4)\n", "x=area(4)\n"
			goTail, pyTail := "if x!=8 {t.Fatal()}", "assert x==8"
			switch name {
			case "Mixed":
				goSetup += "if x<=0 {t.Fatal()}\n"
				pySetup += "assert x>0\n"
			case "Alias":
				goSetup += "y:=x\n"
				pySetup += "y=x\n"
				a, b = "if y<=0 {t.Fatal()}", "assert y>0"
			case "Same":
				a, b = "if x<=0 {t.Fatal()}", "assert x>0"
			case "Insert":
				a, b = "", ""
			case "Sole":
				goSetup, pySetup, goTail, pyTail = "", "", "", ""
			case "Caught":
				goTail += "\nhandled()"
				pyTail += "\ntry:\n    raise ValueError()\nexcept ValueError:\n    pass"
			case "Dead":
				goTail += "\nif false {panic(1)}"
				pyTail += "\nif False:\n    raise ValueError()"
			case "Open":
				goSetup += "time.Unix(1,0).Hour()\n"
				pySetup += "math.sqrt(1)\n"
			}
			if after || name == "Retain" {
				a, b = "if false {t.Fatal()}", "assert True"
				switch name {
				case "Mixed", "Alias":
					goSetup, pySetup = "x:=area(4)\n", "x=area(4)\n"
				case "Fail":
					a, b = "if true {t.Fatal()}", "assert False"
				case "Other":
					a, b = "if area(5)!=10 {t.Fatal()}", "assert area(5)==10"
				case "Both":
					a += "\nif area(5)!=10 {t.Fatal()}"
					b += "\nassert area(5)==10"
				}
			}
			g += fmt.Sprintf("func Test%s(t *testing.T){\n%s%s\n%s\n}\n", name, goSetup, a, goTail)
			p += fmt.Sprintf("def test_%s():\n    %s\n", name, strings.ReplaceAll(pySetup+b+"\n"+pyTail, "\n", "\n    "))
		}
		return map[string]string{
			"lib.go":      `package p
func area(n int) int {return n*2}
func recoverHere(){defer func(){recover()}();panic(1)}
func handled(){recoverHere()}
`,
			"lib.py":      "def area(n): return n*2\n",
			"lib_test.go": g,
			"test_lib.py": p,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T504", "T405")
	want := map[string]string{}
	for _, prefix := range []string{"Test", "test_"} {
		want[prefix+"Replace"] = "T504"
		want[prefix+"Mixed"] = "T504"
		want[prefix+"Dead"] = "T504"
		want[prefix+"Caught"] = "T504"
		want[prefix+"Sole"] = "T405"
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID != want[g.Test] {
				t.Errorf("%s unexpected %s: %s", g.Test, f.Rule.ID, f.Evidence)
			}
			if f.Rule.ID == "T504" && (!strings.Contains(f.Evidence, "area(3)") || strings.Contains(f.Evidence, "x>0") || strings.Contains(f.Evidence, "x<=0")) {
				t.Errorf("%s wrong lost check: %s", g.Test, f.Evidence)
			}
			delete(want, g.Test)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
}
