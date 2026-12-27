package main

import (
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

func scanCurrent(t *testing.T, opts engine.Options) *engine.Report {
	t.Helper()
	p := bundledPlanForTests(t)
	opts.Severity = "low"
	return mustScan(t, p, opts)
}

func TestLoopAnswers(t *testing.T) {
	shared := map[string]string{
		"prod.py": `COLORS = {"a": "red", "b": "blue"}
def items():
    return ["a", "b"]
def pick(x):
    return COLORS[x]
def pick_argv(x):
    return COLORS[x]
`,
		"prod.go": `package p
var colors = map[string]string{"a": "red", "b": "blue"}
func items() []string { return []string{"a", "b"} }
func pick(x string) string { return colors[x] }
func pickArgv(x string) string { return colors[x] }
func pickConsumed(x string) string { return colors[x] }
func observe(s string) int { return len(s) }
`,
	}
	cases := map[string][2]string{
		"test_answer.py": {"from prod import items, pick\ndef test_a():\n for x in items():\n  y=pick(x)\n  assert y in ['red','blue']\n  %s\n", "assert y == x"},
		"answer_test.go": {`package p
import (
	s "slices"
	"testing"
)
func TestA(t *testing.T){for _,x:=range items(){y:=pick(x);if !s.Contains([]string{"red","blue"},y){t.Fatal()}; %s}}`, "if y!=x{t.Fatal()}"},
		"test_argv.py": {"import sys\nfrom prod import pick_argv\ndef test_argv():\n for x in sys.argv[1:]:\n  y=pick_argv(x)\n  assert y in ['red','blue']\n  %s\n", "assert y == x"},
		"argv_test.go": {`package p
import (
	"os"
	s "slices"
	"testing"
)
func TestArgv(t *testing.T){for _,x:=range os.Args[1:]{y:=pickArgv(x);if !s.Contains([]string{"red","blue"},y){t.Fatal()}; %s}}`, "if y!=x{t.Fatal()}"},
		"consumed_test.go": {`package p
import (
	s "slices"
	"testing"
)
func TestConsumed(t *testing.T){for _,x:=range items(){y:=pickConsumed(x);if !s.Contains([]string{"red","blue"},y){_ = observe(y); t.Fatal()}; %s}}`, "if y!=x{t.Fatal()}"},
		"test_unresolved.py": {"def test_unresolved():\n for x in unknown_items():\n  y=unknown_pick(x)\n  assert y in ['red','blue']\n  %s\n", "assert y == x"},
		"answer.rs":          {`#[test] fn probe(){for x in items(){let y=pick(x);assert!(["red","blue"].contains(&y));%s}}`, "assert_eq!(y,x);"},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases["answer.test."+ext] = [2]string{`test("a",()=>{for(const x of items()){const y=pick(x);expect(["red","blue"]).toContain(y);%s}})`, "expect(y).toBe(x)"}
	}
	weak, strong := map[string]string{}, map[string]string{}
	for path, src := range shared {
		weak[path] = src
		strong[path] = src
	}
	for name, pair := range cases {
		weak[name] = fmt.Sprintf(pair[0], "")
		strong[name] = fmt.Sprintf(pair[0], pair[1])
	}
	r := scanRevisions(t, strong, weak, "T309", "T621")
	seen := map[string]bool{}
	for _, g := range r.Groups {
		if g.Declaration.Path == "test_unresolved.py" || g.Declaration.Path == "consumed_test.go" {
			t.Errorf("%s must not be claimed: %+v", g.Declaration.Path, g.Reviews())
			continue
		}
		reviews := g.Reviews()
		wantArgv := g.Declaration.Path == "test_argv.py" || g.Declaration.Path == "argv_test.go"
		if len(reviews) != 1 || reviews[0].Rule.ID != "T309" || reviews[0].Witness.Value != "red" || reviews[0].ReplayScope != "loop" {
			t.Errorf("%s: %+v", g.Declaration.Path, reviews)
			continue
		}
		if wantArgv {
			if len(g.Findings) != 2 || len(reviews[0].Additional) != 1 || reviews[0].Additional[0].Rule.ID != "T621" {
				t.Errorf("%s: want T309+T621, got %+v", g.Declaration.Path, reviews)
				continue
			}
		} else if len(g.Findings) != 1 || len(reviews[0].Additional) != 0 {
			t.Errorf("%s: nonempty resolved loop must not claim T621, got %+v", g.Declaration.Path, reviews)
			continue
		}
		seen[g.Declaration.Path] = true
	}
	for _, want := range []string{"test_answer.py", "answer_test.go", "test_argv.py", "argv_test.go"} {
		if !seen[want] {
			t.Fatalf("missing answer for %s: %v", want, seen)
		}
	}
	requireAnalyzedSurfaces(t, r.Run.Languages, "rs", "js", "ts", "tsx")
	for path, src := range strong {
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	controls := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if controls.Run.Tests != len(cases) || len(controls.Groups) != 0 {
		t.Fatalf("stronger checks did not clear: tests=%d groups=%+v", controls.Run.Tests, controls.Groups)
	}
}

func TestLoopMappingControls(t *testing.T) {
	cases := map[string]string{
		"fixed":      "y=pick(1)\n  assert len(y)==1",
		"different":  "y=pick(x)\n  assert len(y)==1\n  assert y[0]==x",
		"vary":       "y=pick(x)\n  assert y in [x]",
		"contradict": "y=pick(x)\n  assert y in [1,2]\n  assert y in [3,4]",
		"escape":     "y=pick(x)\n  verify(y)\n  assert len(y)==1",
	}
	src := "def test_same():\n for x in [1,1]:\n  assert len(pick(x))==1\ndef test_one():\n for x in [1]:\n  assert len(pick(x))==1\n"
	for name, code := range cases {
		src += "def test_" + name + "():\n for x in items():\n  " + code + "\n"
	}
	files := map[string]string{"test_neg.py": src}
	stageFixture(t, nil, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if r.Run.Tests != len(cases)+2 || len(r.Groups) > 0 {
		for _, g := range r.Groups {
			t.Log(g.Test)
		}
		t.Fatalf("unexpected replay in %d tests", r.Run.Tests)
	}
}

func TestLoopEvidenceStaysWithTheLoop(t *testing.T) {
	const prefix = "from lib import pick\n"
	const path = "test_loop.py"
	for _, other := range []string{"pick(2) in [1,2]", "pick(2)==2"} {
		t.Run(other, func(t *testing.T) {
			base := map[string]string{
				"lib.py":    "def pick(x):\n return x\n",
				path:        prefix + "def test_loop():\n for x in [1,2]:\n  assert pick(x)==x\n",
				"test_a.py": prefix + "def test_first():\n assert pick(1)==1\n",
				"test_b.py": prefix + "def test_second():\n assert " + other + "\n",
			}
			stageFixture(t, base, map[string]string{path: prefix + "def test_loop():\n for x in [1,2]:\n  assert pick(x) in [1,2]\n"})
			for _, opts := range []engine.Options{{}, {Base: "HEAD"}, {Base: "HEAD", Direct: true}} {
				opts.Rules = []string{"T309"}
				r := scanCurrent(t, opts)
				if len(r.Run.Errors) != 0 || len(r.Groups) != 1 || len(r.Groups[0].Findings) != 1 {
					t.Fatalf("%+v: %+v", opts, r.Run)
				}
				f := r.Groups[0].Findings[0]
				if f.ReplayScope != "loop" || f.Witness == nil || !f.Witness.Validated || f.Witness.Value != "1" || f.Span.Path != path || len(f.Related) == 0 {
					t.Fatalf("%+v: %+v", opts, f)
				}
				for _, site := range f.Related {
					if site.Path != path {
						t.Fatalf("unrelated site %+v in %+v", site, f)
					}
				}
			}
		})
	}
}

func TestIterationShapes(t *testing.T) {
	files := map[string]string{
		"prod.py":        "def keys():\n    return ['a', 'b']\ndef lookup(k):\n    return [k]\n",
		"test_single.py": "from prod import keys, lookup\ndef test_one():\n for k in keys():\n  assert len(lookup(k))==1\n",
		"one.test.js":    `it("one",()=>{for(const k of keys()){expect(lookup(k)).toHaveLength(1)}})`,
		"list.rs":        `#[test] fn one(){for k in keys(){let xs: Vec<i32> = lookup(k); assert_eq!(xs.len(),1);}}`,
		"prod.go":        "package p\nfunc keys() []string { return []string{\"a\", \"b\"} }\nfunc lookup(k string) []string { return []string{k} }\n",
		"list_test.go": `package p
import "testing"
func TestOne(t *testing.T){for _,k:=range keys(){if len(lookup(k))!=1{t.Fatal()}}}`,
	}
	stageFixture(t, nil, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if len(r.Groups) != 2 {
		t.Fatal(r.Groups)
	}
	requireAnalyzedSurfaces(t, r.Run.Languages, "js", "rs")
	for _, g := range r.Groups {
		if w := g.Findings[0].Witness; w.Type != "shape" || w.Value == "" {
			t.Fatal(w)
		}
	}
}

func TestOpaqueLoopInputWithFixedCollection(t *testing.T) {
	files := map[string]string{
		"go.mod": "module demo.local/check",
		"palette/paint.go": `package palette
var inputs=[]int{1,2}
const Zero=0
func Inputs()[]int{return append([]int(nil),inputs...)}
func Colors()[]string{return []string{"blue","red"}}
func Paint(x int)string{if x==1{return "red"};return "blue"}`,
		"palette/specific_test.go": `package palette
import "testing"
func TestMappings(t *testing.T){
 if Paint(1)!="red"{t.Fatal()}
 if Paint(2)!="blue"{t.Fatal()}
}`,
		"palette/range_test.go": `package palette_test
import ("slices";"testing";p "demo.local/check/palette")
func TestRange(t *testing.T){
 colors:=p.Colors()
 for _,x:=range p.Inputs(){
  if x==p.Zero {continue}
  if !slices.Contains(colors,p.Paint(x)){t.Fatal()}
 }
}`,
	}
	stageFixture(t, nil, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if len(r.Groups) != 1 {
		t.Fatal(r.Groups)
	}
	f := r.Groups[0].Findings[0]
	linked := slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == "palette/specific_test.go" })
	if linked || f.ReplayScope != "loop" || f.Witness == nil || f.Witness.Type != "member" || !f.Witness.Validated {
		t.Fatal(f)
	}
}

func TestNonemptyCollectionsClearT621(t *testing.T) {
	files := map[string]string{
		"direct.test.ts": `import { test, expect } from "vitest"
test("empty list", () => {
  const ns: number[] = [];
  for (const n of ns) expect(n).toBeTruthy();
});
test("fixed list", () => {
  const ns: number[] = [1];
  for (const n of ns) expect(n).toBeTruthy();
});`,
		"direct.rs": `#[test]
fn empty_array() {
    let ns: [i32; 0] = [];
    for n in ns { assert_eq!(n, 1); }
}
#[test]
fn fixed_array() {
    let ns: [i32; 1] = [1];
    for n in ns { assert_eq!(n, 1); }
}`,
		"iter.test.ts": `describe("g", () => {
  const TARGETS = ["a", "b"] as const;
  test("captured map", () => {
    const ys = TARGETS.map((x) => transform(x));
    for (const y of ys) expect(y).toBeTruthy();
  });
  test("object entries literal", () => {
    const members = { a: 1, b: 2 };
    for (const [k, v] of Object.entries(members)) expect(v).toBe(1);
  });
  test("dynamic entries", () => {
    for (const [k, v] of Object.entries(fetch())) expect(v).toBe(1);
  });
  test("dynamic map", () => {
    for (const y of fetch().map((x) => x)) expect(y).toBeTruthy();
  });
});`,
		"iter.rs": `#[cfg(test)]
mod tests {
  impl Set {
    fn iter_all() -> impl Iterator<Item = Self> {
      (0b0000_0000..0b1000_0000).map(Self)
    }
  }
  #[test]
  fn nonempty_impl_iter() {
    for s in Set::iter_all() { assert!(ok(s)); }
  }
  #[test]
  fn dynamic_iter() {
    for s in fetch().map(wrap) { assert!(ok(s)); }
  }
}`,
		"prod.py": `def nonempty():
    return [1, 2]

def empty():
    return []

def from_source(xs):
    return xs
`,
		"test_iter.py": `import sys
from prod import empty, from_source, nonempty

def rows():
    yield 1
    yield 2

def test_generator():
    for x in rows():
        assert x > 0

def test_resolved_nonempty():
    for x in nonempty():
        assert x > 0

def test_resolved_empty():
    for x in empty():
        assert x > 0

def test_unresolved_call():
    for x in fetch():
        assert x > 0

def test_resolved_unknown_size():
    for x in from_source(fetch()):
        assert x > 0

def test_argv():
    for x in sys.argv[1:]:
        assert x > 0
`,
		"prod.go": `package iter

func Nonempty() []int          { return []int{1, 2} }
func Empty() []int             { return []int{} }
func FromSource(xs []int) []int { return xs }
`,
		"iter_test.go": `package iter

import (
	"os"
	"testing"
)

func TestResolvedNonempty(t *testing.T) {
	for _, x := range Nonempty() {
		if x != 1 {
			t.Fatal()
		}
	}
}

func TestResolvedEmpty(t *testing.T) {
	for _, x := range Empty() {
		if x != 1 {
			t.Fatal()
		}
	}
}

func TestUnresolvedCall(t *testing.T) {
	for _, x := range fetch() {
		if x != 1 {
			t.Fatal()
		}
	}
}

func TestResolvedUnknownSize(t *testing.T) {
	for _, x := range FromSource(fetch()) {
		if x != 1 {
			t.Fatal()
		}
	}
}

func TestArgv(t *testing.T) {
	for _, x := range os.Args[1:] {
		if x != "a" {
			t.Fatal()
		}
	}
}
`,
	}
	stageFixture(t, nil, files)
	want := []string{"TestArgv", "TestResolvedEmpty", "empty list", "empty_array", "test_argv", "test_resolved_empty"}
	for _, workers := range []int{1, 6} {
		r := scanCurrent(t, engine.Options{Rules: []string{"T621"}, Workers: workers, Diagnostics: true})
		requireSingleChecks(t, r, map[string]int{"go": 5, "py": 6, "ts": 6, "rs": 4})
		var got []string
		for _, g := range r.Groups {
			got = append(got, g.Test)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("workers=%d: T621 groups=%v, want %v", workers, got, want)
		}
	}
}

func TestT621MultiLoopLinkedVisitControls(t *testing.T) {
	files := map[string]string{
		"prod.py": `import sys

def fetch():
    return sys.argv[1:]
`,
		"test_multi_loop.py": `from prod import fetch

def noop(row):
    return None

def test_nonempty_checked_then_dynamic_checkfree():
    for x in [1, 2]:
        assert x > 0
    for y in fetch():
        noop(y)

def test_dynamic_checkfree_then_dynamic_checked():
    for y in fetch():
        noop(y)
    for x in fetch():
        assert x == "ok"

def test_all_checkfree_loops():
    for x in [1, 2]:
        noop(x)
    for y in fetch():
        noop(y)
`,
	}
	stageFixture(t, nil, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T621"}})
	if r.Run.Tests != 3 {
		t.Fatalf("discovered %d tests, want 3", r.Run.Tests)
	}
	var got []string
	for _, g := range r.Groups {
		got = append(got, g.Test)
	}
	want := []string{"test_dynamic_checkfree_then_dynamic_checked"}
	if !slices.Equal(got, want) {
		t.Fatalf("T621 groups=%v, want %v", got, want)
	}
}

func TestLoopAnswerNeedsElement(t *testing.T) {
	files := map[string]string{
		"prod.py": "def wrap(word):\n    return [word]\n",
		"test_words.py": `from prod import wrap

def test_consume():
    words = ["map", "lake"]
    while words:
        assert len(wrap(words[0])) == 1
        words = words[1:]

def test_each():
    for word in ["map", "lake"]:
        assert len(wrap(word)) == 1
`,
		"prod.go": "package p\nfunc wrap(n int) []int { return []int{n} }\n",
		"words_test.go": `package p
import "testing"
func TestConsume(t *testing.T) {
 queue := []int{5,7}
 for len(queue) > 0 {
  if len(wrap(queue[0])) != 1 { t.Fatal() }
  queue = queue[1:]
 }
}
func TestEach(t *testing.T) {
 for _, n := range []int{5,7} {
  if len(wrap(n)) != 1 { t.Fatal() }
 }
}`,
	}
	stageFixture(t, nil, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if len(r.Run.Errors) != 0 || r.Run.Tests != 4 || r.Run.Checks != 4 {
		t.Fatalf("tests=%d checks=%d errors=%+v", r.Run.Tests, r.Run.Checks, r.Run.Errors)
	}
	var got []string
	for _, g := range r.Groups {
		if g.Findings[0].Witness.Type != "shape" {
			t.Fatal(g)
		}
		got = append(got, g.Test)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"TestEach", "test_each"}) {
		t.Fatalf("T309 on %v", got)
	}
}

func TestSubstringLoopAnswers(t *testing.T) {
	files := map[string]string{
		"prod.py": "def sign(x) -> str:\n    return '-' if x < 0 else '+'",
		"test_sign.py": `from prod import sign

def test_sign():
    for x in [-1, 1]:
        assert sign(x) in "+-"

def test_required():
    for x in [-1, 1]:
        mark = sign(x)
        assert mark in "+-"
        assert mark != "+-"

def test_negated():
    for x in [-1, 1]:
        assert sign(x) not in "abc"
`,
		"sign.go": "package demo\nfunc sign(x int) string { if x < 0 { return \"-\" }; return \"+\" }",
		"sign_test.go": `package demo
import ("testing"; "github.com/stretchr/testify/assert")

func TestSign(t *testing.T) {
    for _, x := range []int{-1,1} { assert.Contains(t, "+-", sign(x)) }
}
func TestRequired(t *testing.T) {
    for _, x := range []int{-1,1} {
        mark := sign(x)
        assert.Contains(t, "+-", mark)
        assert.NotEqual(t, "+-", mark)
    }
}
func TestNegated(t *testing.T) {
    for _, x := range []int{-1,1} { assert.NotContains(t, "abc", sign(x)) }
}
`,
	}
	r := scanTempFiles(t, files, "T309")
	if r.Run.Tests != 6 || len(r.Groups) != 2 {
		t.Fatalf("got %d tests and %d groups", r.Run.Tests, len(r.Groups))
	}
	want := map[string]bool{"TestSign": true, "test_sign": true}
	for _, g := range r.Groups {
		if !want[g.Test] || len(g.Findings) != 1 {
			t.Fatalf("unexpected findings for %s", g.Test)
		}
		w := g.Findings[0].Witness
		if w == nil || w.Type != "text" || !w.Validated || w.Value != "+-" {
			t.Errorf("%s: unexpected substring witness %+v", g.Test, w)
		}
		delete(want, g.Test)
	}
}
