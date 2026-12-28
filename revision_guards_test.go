package main

import (
	"fmt"
	"strings"
	"testing"
)

const guardProduction = `package p
func area(n int) int {return n*2}
func recoverHere(){defer func(){recover()}();panic(1)}
func handled(){recoverHere()}
`

func TestReplacedGuards(t *testing.T) {
	files := func(after bool) map[string]string {
		g := "package p\nimport (\"testing\"; \"time\")\n"
		p := "from lib import area\nimport math\n"
		for _, name := range []string{"Replace", "Equal", "Unequal", "Mixed", "Insert", "Retain", "Alias", "Same", "Other", "Fail", "Both", "Sole", "Open", "Caught", "Dead"} {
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
				case "Equal":
					a, b = "if 1!=1 {t.Fatal()}", "assert 1==1"
				case "Unequal":
					a, b = "if 1!=2 {t.Fatal()}", "assert 1==2"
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
			"lib.go":      guardProduction,
			"lib.py":      "def area(n): return n*2\n",
			"lib_test.go": g,
			"test_lib.py": p,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T501", "T502", "T503", "T504", "T651", "T652", "T654", "T405")
	want := map[string]string{}
	for _, prefix := range []string{"Test", "test_"} {
		want[prefix+"Replace"] = "T504"
		want[prefix+"Equal"] = "T504"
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

func TestRemovedGuardIdentity(t *testing.T) {
	t.Parallel()
	files := func(flag string, revised, reverse bool) map[string]string {
		g, p := "if area(3)!=6 { t.Fatal() }", "assert area(3)==6"
		if revised {
			g, p = "if false { t.Fatal() }", "assert True"
		}
		keep, live := "if area(4)!=8 { t.Fatal() }", "assert area(4)==8"
		if reverse {
			g, keep = keep, g
			p, live = live, p
		}
		return map[string]string{
			"lib.go":      "package p\nvar quiet,optimize bool\nfunc area(n int)int{return n*2}\n",
			"lib.py":      "def area(n): return n*2\n",
			"lib_test.go": fmt.Sprintf("package p\nimport \"testing\"\nfunc TestScore(t *testing.T){\n%s\n%s\nif %s {return}\n}\n", g, keep, flag),
			"test_lib.py": fmt.Sprintf("from lib import area\nfrom sys import flags\ndef test_score():\n    %s\n    %s\n    if flags.%s: return\n", p, live, flag),
		}
	}
	dir := initGitFixture(t, files("quiet", false, false))
	scan := binaryScanner(t, buildThinmintBinary(t))
	ids := map[string]string{}
	for _, flag := range []string{"quiet", "optimize"} {
		for _, reverse := range []bool{false, true} {
			writeGateFiles(t, dir, files(flag, true, reverse))
			r := scan(dir, "--changed", "HEAD", "--direct", "--rule", "T504")
			if len(r.Groups) != 2 {
				t.Fatalf("%s reversed=%t got %d groups", flag, reverse, len(r.Groups))
			}
			for _, g := range r.Groups {
				if len(g.Findings) != 1 {
					t.Fatalf("%s: expected one loss", g.Test)
				}
				f := g.Findings[0]
				literal := map[string]string{"TestScore": "false", "test_score": "True"}[g.Test]
				if f.ID == "" || ids[g.Test] != "" && ids[g.Test] != f.ID || literal == "" || !strings.Contains(f.Evidence, literal) || !strings.Contains(f.Evidence, "area(3)") {
					t.Errorf("%s: prior %s, id %s, evidence %s", g.Test, ids[g.Test], f.ID, f.Evidence)
				}
				ids[g.Test] = f.ID
			}
		}
	}
}

func TestAllChecksLostRequiresSuccess(t *testing.T) {
	files := func(after bool) map[string]string {
		g := "package p\nimport \"testing\"\n"
		p := "from lib import area\n"
		for _, tc := range []struct{ name, goBody, pyBody string }{
			{"Drop", "_ = area(3)", "area(3)"},
			{"Fail", "panic(1)", "raise ValueError()"},
			{"Fatal", "t.Fatal()", "raise AssertionError()"},
			{"Caught", "handled()", "try:\n        raise ValueError()\n    except ValueError:\n        pass"},
		} {
			if !after {
				tc.goBody, tc.pyBody = "if area(3)!=6 {t.Fatal()}", "assert area(3)==6"
			}
			g += fmt.Sprintf("func Test%s(t *testing.T){%s}\n", tc.name, tc.goBody)
			p += fmt.Sprintf("def test_%s():\n    %s\n", tc.name, tc.pyBody)
		}
		return map[string]string{
			"lib.go":      guardProduction,
			"lib.py":      "def area(n): return n*2\n",
			"lib_test.go": g,
			"test_lib.py": p,
		}
	}
	r := scanRevisions(t, files(false), files(true), "T502", "T504")
	want := map[string]bool{"TestDrop": true, "test_Drop": true, "TestCaught": true, "test_Caught": true}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if !want[g.Test] || f.Rule.ID != "T502" || !strings.Contains(f.Evidence, "area(3)") {
				t.Errorf("%s unexpected %s: %s", g.Test, f.Rule.ID, f.Evidence)
			}
			delete(want, g.Test)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
}
