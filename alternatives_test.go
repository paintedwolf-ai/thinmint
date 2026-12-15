package main

import (
	"os"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thin/internal/engine"
)

func alternativePairs() []rulePair {
	const tied = "from lib import choose\ndef test_a():\n    assert choose(2,2)==2\ndef test_b():\n    assert "
	const guard = "from lib import capped\ndef test_a():\n    assert capped(3,8)==3\ndef test_b():\n    assert "
	const limit = "from lib import below\ndef test_a():\n    assert below(3,8)==True\ndef test_b():\n    assert below(9,8)==False\n"
	return []rulePair{
		{"T665", "test_paired_inputs.py", "", tied + "choose(5,5)==5\n", tied + "choose(5,4)==5\n"},
		{"T666", "test_guard.py", "", guard + "capped(8,8)==8\n", guard + "capped(9,8)==8\n"},
		{"T667", "test_boundary.py", "", limit, limit + "def test_c():\n    assert below(8,8)==False\n"},
	}
}

func TestCompetingBehaviors(t *testing.T) {
	files := map[string]string{
		"lib.go": `package sample
func first(a,b int)int{return a}
func capAt(a,b int)int{if a>b{return b};return a}
func follows(a,b int)bool{return a>=b}`,
		"suite_test.go": `package sample
func TestA(t *testing.T){if first(2,2)!=2{t.Fatal()}}
func TestB(t *testing.T){if first(4,4)!=4{t.Fatal()}}
func TestC(t *testing.T){if capAt(4,3)!=3{t.Fatal()}}
func TestD(t *testing.T){if capAt(3,3)!=3{t.Fatal()}}
func TestE(t *testing.T){if follows(3,4)!=false{t.Fatal()}}
func TestF(t *testing.T){if follows(5,4)!=true{t.Fatal()}}`,
		"lib.py": `def first(a,b): return a
def cap_at(a,b): return b if a>b else a
def follows(a,b): return a>=b`,
		"test_lib.py": `from lib import first,cap_at,follows
def test_a(): assert first(2,2)==2
def test_b(): assert first(4,4)==4
def test_c(): assert cap_at(4,3)==3
def test_d(): assert cap_at(3,3)==3
def test_e(): assert follows(3,4)==False
def test_f(): assert follows(5,4)==True`,
		"lib.rs": `fn first(a:i32,b:i32)->i32 {a}
fn cap_at(a:i32,b:i32)->i32 { if a>b {b} else {a} }
fn follows(a:i32,b:i32)->bool {a>=b}
#[test] fn a(){assert_eq!(first(2,2),2);}
#[test] fn b(){assert_eq!(first(4,4),4);}
#[test] fn c(){assert_eq!(cap_at(4,3),3);}
#[test] fn d(){assert_eq!(cap_at(3,3),3);}
#[test] fn e(){assert_eq!(follows(3,4),false);}
#[test] fn f(){assert_eq!(follows(5,4),true);}`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["lib"+ext+"."+ext] = `export function first(a,b){return a}
export function capAt(a,b){return a>b?b:a}
export function follows(a,b){return a>=b}`
		files["suite.test."+ext] = `import {first,capAt,follows} from "./lib` + ext + `"
test("a",()=>{expect(first(2,2)).toBe(2)})
test("b",()=>{expect(first(4,4)).toBe(4)})
test("c",()=>{expect(capAt(4,3)).toBe(3)})
test("d",()=>{expect(capAt(3,3)).toBe(3)})
test("e",()=>{expect(follows(3,4)).toBe(false)})
test("f",()=>{expect(follows(5,4)).toBe(true)})`
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rules := []string{"T665", "T666", "T667"}
	run := func() map[string]int {
		r, err := engine.Scan(p, engine.Options{Workers: 2, Severity: "low", Rules: rules})
		if err != nil {
			t.Fatal(err)
		}
		if r.Run.Tests != 36 {
			t.Fatalf("missing cases: %d", r.Run.Tests)
		}
		counts := map[string]int{}
		for _, g := range r.Groups {
			for _, f := range g.Findings {
				if len(f.Related) == 0 || f.Witness == nil {
					t.Errorf("missing case evidence: %+v", f)
				}
				counts[g.Language+"/"+f.Rule.ID]++
			}
		}
		return counts
	}
	hits := run()
	for _, lang := range []string{"go", "py", "rs", "js", "ts", "tsx"} {
		for _, id := range rules {
			if hits[lang+"/"+id] != 1 {
				t.Errorf("expected one witness for %s/%s, got %d", lang, id, hits[lang+"/"+id])
			}
		}
	}
	// Keep each expected value unchanged while separating argument values,
	// requiring the opposite branch and exercising the inclusive boundary.
	change := strings.NewReplacer("(4,4)", "(4,1)", "(3,3)", "(3,4)", "(5,4)", "(4,4)")
	for path, src := range files {
		if err := os.WriteFile(path, []byte(change.Replace(src)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if falseHits := run(); len(falseHits) > 0 {
		t.Errorf("distinguishing controls still matched: %v", falseHits)
	}
}

func TestAlternativeReplayRequiresInputAndExactNumbers(t *testing.T) {
	const src = `export function pick(a,b){return a<b?a:b}`
	const checks = `import {pick} from "./choice"
test("a",()=>{expect(pick(1,3)).toBe(1)})
test("b",()=>{expect(pick(2,3)).toBeLessThan(4)})`
	files := map[string]string{"choice.ts": src, "choice.test.ts": checks}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		source, tests string
		expected      int
	}{
		{src, checks, 1},
		{strings.Replace(src, "a<b", "true", 1), checks, 0},
		{strings.Replace(src, "a<b", "a<=a", 1), checks, 0},
		{src, strings.Replace(checks, "LessThan(4)", "LessThan(9007199254740993)", 1), 0},
		{src, strings.Replace(checks, "LessThan(4)", "LessThan(2)", 1), 0},
	} {
		for path, data := range map[string]string{"choice.ts": tc.source, "choice.test.ts": tc.tests} {
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		r, err := engine.Scan(p, engine.Options{Workers: 1, Severity: "low", Rules: []string{"T666"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Groups) != tc.expected {
			t.Errorf("%+v: matched %d groups", tc, len(r.Groups))
		}
	}
}
