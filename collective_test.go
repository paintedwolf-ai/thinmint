package main

import (
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func collectivePairs() []rulePair {
	const prefix = "from lib import bump\ndef test_strong():\n    assert bump(2)==3\ndef test_other():\n    "
	const table = "import pytest\nfrom lib import bump\n@pytest.mark.parametrize('arg',[2,3])\ndef test_table(arg):\n    "
	return []rulePair{
		{"T645", "test_stronger.py", "", prefix + "assert bump(2)>0\n", prefix + "assert bump(3)>0\n"},
		{"T646", "test_partition.py", "", table + "assert bump(arg)>0\n", "import pytest\nfrom lib import bump\n@pytest.mark.parametrize('arg,expected',[(2,3),(3,4)])\ndef test_table(arg,expected):\n    assert bump(arg)==expected\n"},
	}
}

func TestOrderedCollectiveEvidence(t *testing.T) {
	files := map[string]string{
		"lib.py": "def inc(n):\n    return n+1\n",
		"test_a.py": `from lib import inc
def test_first():
    assert inc(2)==3
def test_overlapping():
    assert inc(11)>3
def test_unrelated():
    assert inc(88)==89
def test_reverse():
    assert inc(4)>0
def test_alias():
    assert inc(5)==6
`,
		"test_b.py": `from lib import inc as plus
def test_weak():
    assert plus(2)>0
def test_overlap_only():
    assert plus(11)<14
def test_distinct():
    assert plus(7)==8
def test_reverse_strong():
    assert plus(4)==5
def test_bounds():
    final=plus(5)
    assert final>=6
    assert final<=6
`,
		"inc.go": `package sample
func inc(n int)int{return n+1}`,
		"inc_test.go": `package sample
func TestExact(t *testing.T){if inc(2)!=3{t.Fatal()}}
func TestLoose(t *testing.T){if inc(2)<=0{t.Fatal()}}
func TestDifferent(t *testing.T){if inc(3)<=0{t.Fatal()}}
func TestRows(t *testing.T){
for _,r:=range []struct{name string; input int}{{name:"first",input:10},{name:"second",input:11}}{
t.Run(r.name,func(t *testing.T){if inc(r.input)<=0{t.Fatal()}})
}
}`,
		"inc.rs": `fn inc(n:i32)->i32{n+1}
#[test] fn exact(){assert_eq!(inc(2),3);}
#[test] fn loose(){assert!(inc(2)>0);}
#[test] fn different(){assert!(inc(3)>0);}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["math"+ext+"."+ext] = `export function inc(n){return n+1;}`
		files["cases.test."+ext] = `import {inc} from "./math` + ext + `"
test("exact",()=>{expect(inc(2)).toBe(3)})
test("loose",()=>{expect(inc(2)).toBeGreaterThan(0)})
test("different",()=>{expect(inc(3)).toBeGreaterThan(0)})
it.each([10,11])("row",n=>{expect(inc(n)).toBeGreaterThan(0)})`
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	run := func(workers int, paths ...string) *engine.Report {
		r, err := engine.Scan(p, engine.Options{Workers: workers, Paths: paths, Severity: "low", Diagnostics: true, Rules: []string{"T645", "T642", "T646"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Diagnostics) != len(r.Inventory) || len(r.Inventory) != r.Run.Tests {
			t.Fatal("incomplete inventory")
		}
		for i, u := range r.Inventory {
			if u.Declaration != r.Diagnostics[i].Test || u.Path != r.Diagnostics[i].Declaration.Path {
				t.Fatal("scrambled inventory")
			}
		}
		return r
	}
	r := run(1)
	if !reflect.DeepEqual(r, run(4)) {
		t.Fatal("worker scheduling changed evidence")
	}
	if restricted := run(2, "test_a.py", "test_b.py"); len(restricted.Groups) != 0 {
		t.Fatal("path filter compared across files")
	}
	counts := map[string]int{}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			counts[g.Language+"/"+f.Rule.ID]++
			seen := false
			for _, u := range r.Inventory {
				if u.Path == g.Declaration.Path && u.Declaration == g.Test && u.Tier == g.Severity && slices.Contains(u.Rules, f.Rule.ID) {
					seen = true
					break
				}
			}
			if !seen {
				t.Errorf("finding missing from inventory: %s %s", g.Test, f.Rule.ID)
			}
			if g.Language == "py" && !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path != f.Span.Path }) {
				t.Errorf("missing peer declaration: %+v", f)
			}
			if f.Rule.ID == "T645" {
				if !slices.Contains([]string{"test_weak", "test_reverse", "TestLoose", "loose"}, g.Test) {
					t.Errorf("wrong subject %s", g.Test)
				}
				n, err := strconv.Atoi(f.Witness.Value)
				rejected := 3
				if g.Test == "test_reverse" {
					rejected = 5
				}
				if err != nil || n <= 0 || n == rejected {
					t.Errorf("bad witness %+v", f.Witness)
				}
			}
		}
	}
	for _, lang := range []string{"go", "rs", "js", "ts", "tsx", "py"} {
		want := 1
		if lang == "py" {
			want = 2
		}
		if counts[lang+"/T645"] != want {
			t.Errorf("%s strict mismatch: %v", lang, counts)
		}
		if lang != "py" && lang != "rs" && counts[lang+"/T646"] != 1 {
			t.Errorf("%s parameter mismatch: %v", lang, counts)
		}
	}
	if counts["py/T642"] != 1 {
		t.Errorf("aliases not compared: %v", counts)
	}
}
