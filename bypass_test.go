package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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
        assert actual == "ok"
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

func TestReturnOnObservedResult(t *testing.T) {
	files := map[string]string{
		"calc.go": "package p\nfunc next(x int) int { return x+1 }",
		"calc_test.go": `package p; import "testing"
func TestBypass(t *testing.T){x:=next(3);if x==0{return};if x!=4{t.Fatal()}}
func TestFailed(t *testing.T){x:=next(3);if x==0{t.Error("missing");return};if x!=4{t.Fatal()}}
func TestSkip(t *testing.T){x:=next(3);if x==0{t.Skip();return};if x!=4{t.Fatal()}}
func TestCleanup(t *testing.T){x:=next(3);defer unknown(x);if x==0{return};if x!=4{t.Fatal()}}`,
		"lib.rs": `fn next(x:i32)->i32 { x + 1 }
 #[test] fn bypass(){let x=next(3);if x==0 {return;}assert_eq!(x,4);}
 #[test] fn unrelated(){let x=next(3);if x==0 {return;}assert_eq!(next(4),5);}`,
		"numbers.py": "def inc(x):\n    return x+1\n",
		"test_numbers.py": `from numbers import inc

def test_bypass():
    x=inc(3)
    if 0==x:
        return
    assert x==4

def test_same():
    x=inc(3)
    if x==4:
        return
    assert x==4

def test_error():
    _,err=validate()
    if err is not None:
        return
    assert err is None

def test_unrelated():
    x=inc(3)
    if mode==0:
        return
    assert x==4

def test_prechecked():
    x=inc(3)
    assert x>0
    if x==0:
        return
    assert x==4

def test_mock():
    sink.assert_called_once()
`,
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		files["calc"+ext+"."+ext] = "export function inc(x){return x+1}"
		files["calc"+ext+".test."+ext] = `import {inc} from "./calc` + ext + `"
 it("bypass",()=>{const x=inc(3);if (x===0) return;expect(x).toBe(4)})
 it("other",()=>{const x=inc(3);if (x===0) return;expect(inc(3)).toBe(4)})`
	}
	scanRevisions(t, files, files)
	p := bundledPlanForTests(t)
	r, err := engine.Scan(p, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, g := range r.Groups {
		if g.Test == "test_mock" {
			t.Errorf("a mock invocation is an observation: %+v", g)
		}
		for _, f := range g.Findings {
			if f.Rule.ID != "T623" {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(g.Test), "bypass") || len(f.Related) < 2 {
				t.Errorf("invalid path proof for %s: %+v", g.Test, f)
			}
			seen[g.Language]++
		}
	}
	for _, lang := range []string{"go", "py"} {
		if seen[lang] != 1 {
			t.Errorf("%s result bypasses: %v", lang, seen)
		}
	}
	requireAnalyzedSurfaces(t, r.Run.Languages, "rs", "js", "ts", "tsx")
}

func TestTF14Guards(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		files map[string]string
		want  bool
	}{
		{
			name: "T622 unverified environment guard withholds",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def work(n):\n    return n + 1\n",
				"test_g.py": "from app import work\nimport os\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        return\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T622 ambient guard calling pytest.skip clears",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def work(n):\n    return n + 1\n",
				"test_g.py": "from app import work\nimport os, pytest\n\ndef test_slow():\n    if not os.environ.get('RUN_SLOW'):\n        pytest.skip('slow')\n    assert work(1) == 2\n",
			},
			want: false,
		},
		{
			name: "T622 early return on a result is left to T623",
			rule: "T622",
			files: map[string]string{
				"app.py":    "def ready():\n    return True\n\ndef work(n):\n    return n + 1\n",
				"test_g.py": "from app import ready, work\n\ndef test_prod_guard():\n    if not ready():\n        return\n    assert work(1) == 2\n",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := lossScan(t, nil, tc.files)
			if len(r.Diagnostics) != 1 || r.Diagnostics[0].Skipped || r.Diagnostics[0].Checks == 0 {
				t.Fatalf("expected an active assertion in %s: %+v", tc.name, r.Diagnostics)
			}
			if got := hasRule(r, tc.rule); got != tc.want {
				t.Fatalf("hasRule(%s) = %v, want %v (groups=%d, warnings=%v)", tc.rule, got, tc.want, len(r.Groups), r.Run.Warnings)
			}
		})
	}
}

func TestSameValueEarlyReturn(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			r := scanAllRules(t, map[string]string{
				"source." + ext: "export function next(n) {return n+1}",
				"case.test." + ext: `import {next} from "./source"
test("bypass",()=>{const x=next(1);if(x===0)return;expect(x).toBe(2)})
test("agrees",()=>{const x=next(1);if(x===2)return;expect(x).toBe(2)})
test("changed",()=>{let x=next(1);if(x===0)return;x=next(2);expect(x).toBe(3)})
test("negative",()=>{const x=next(1);if(x===0)return;expect(x).not.toBe(2)})
test("different",()=>{const x=next(1);if(x===0)return;expect(next(2)).toBe(3)})`,
			})
			for _, name := range []string{"bypass", "agrees", "changed", "negative", "different"} {
				if d := requireDiagnostic(t, r, name); d.Checks != 1 {
					t.Errorf("%s: got %d checks", name, d.Checks)
				}
				if hasRuleForTest(*r, "T623", name) != (name == "bypass") {
					t.Errorf("%s: wrong early-return judgment", name)
				}
			}
		})
	}
}

func TestTemplateTagEarlyReturn(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		t.Run(ext, func(t *testing.T) {
			source := "import {test, expect} from 'vitest'; import {next} from './source';\n" +
				"function verify(_, value) { expect(value).toBe(2) }\n" +
				"function stop(_) { throw new Error('invalid') }\n" +
				"function helper() { stop`invalid` }\n" +
				"function get() { expect(1+1).toBe(2); return String.raw }\n"
			cases := []struct {
				name, body   string
				checks       int
				open, bypass bool
			}{
				{"plain", "`value ${x}`", 1, false, true},
				{"checked", "verify`value ${x}`", 1, true, false},
				{"throws", "stop`invalid`", 1, true, false},
				{"wrapped", "helper()", 1, true, false},
				{"explicit", "stop(['invalid'])", 2, false, false},
				{"both", "get()`value ${expect(x).toBe(2)}`", 3, true, false},
			}
			for _, tc := range cases {
				source += "test('" + tc.name + "',()=>{const x=next(1); if(x===0){" + tc.body + "; return} expect(x).toBe(2)})\n"
			}
			r := scanAllRules(t, map[string]string{
				"source." + ext:    "export function next(n) {return n+1}",
				"case.test." + ext: source,
			})
			for _, tc := range cases {
				d := requireDiagnostic(t, r, tc.name)
				if d.Checks != tc.checks || d.Unresolved != tc.open || hasRuleForTest(*r, "T623", tc.name) != tc.bypass {
					t.Errorf("%s: unexpected early return evidence %+v", tc.name, d)
				}
			}
		})
	}
}
