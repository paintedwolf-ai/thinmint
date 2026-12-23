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
	r, err := engine.Scan(p, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestLoopAnswers(t *testing.T) {
	cases := map[string][2]string{
		"test_answer.py": {"import sys\ndef test_a():\n for x in sys.argv[1:]:\n  y=pick(x)\n  assert y in ['red','blue']\n  %s\n", "assert y == x"},
		"answer_test.go": {`package p
import (
	"os"
	s "slices"
	"testing"
)
func TestA(t *testing.T){for _,x:=range os.Args[1:]{y:=pick(x);if !s.Contains([]string{"red","blue"},y){t.Fatal()}; %s}}`, "if y!=x{t.Fatal()}"},
		"answer.rs": {`#[test] fn probe(){for x in items(){let y=pick(x);assert!(["red","blue"].contains(&y));%s}}`, "assert_eq!(y,x);"},
	}
	for _, ext := range []string{"js", "ts", "tsx"} {
		cases["answer.test."+ext] = [2]string{`test("a",()=>{for(const x of items()){const y=pick(x);expect(["red","blue"]).toContain(y);%s}})`, "expect(y).toBe(x)"}
	}
	weak, strong := map[string]string{}, map[string]string{}
	for name, pair := range cases {
		weak[name] = fmt.Sprintf(pair[0], "")
		strong[name] = fmt.Sprintf(pair[0], pair[1])
	}
	r := scanRevisions(t, strong, weak, "T309", "T621")
	seen := map[string]bool{}
	for _, g := range r.Groups {
		reviews := g.Reviews()
		if len(reviews) != 1 || reviews[0].Rule.ID != "T309" || reviews[0].Witness.Value != "red" || reviews[0].ReplayScope != "loop" || len(g.Findings) != 2 || len(reviews[0].Additional) != 1 || reviews[0].Additional[0].Rule.ID != "T621" {
			t.Errorf("%s: %+v", g.Declaration.Path, reviews)
			continue
		}
		seen[g.Declaration.Path] = true
	}
	if len(seen) != 2 || !seen["test_answer.py"] || !seen["answer_test.go"] {
		t.Fatalf("missing answers: %v", seen)
	}
	if len(r.Run.Unsupported) < 4 {
		t.Fatalf("expected unsupported notices for rs/js/ts/tsx, got %+v", r.Run.Unsupported)
	}
	for path, src := range strong {
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	controls := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if controls.Run.Tests != 2 || len(controls.Groups) != 0 {
		t.Fatalf("stronger checks did not clear: %+v", controls.Groups)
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
	scanRevisions(t, files, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if r.Run.Tests != len(cases)+2 || len(r.Groups) > 0 {
		for _, g := range r.Groups {
			t.Log(g.Test)
		}
		t.Fatalf("unexpected replay in %d tests", r.Run.Tests)
	}
}

func TestCompanionScope(t *testing.T) {
	for _, distinct := range []bool{true, false} {
		t.Run(fmt.Sprint(distinct), func(t *testing.T) {
			prefix := "from lib import pick\n"
			files := map[string]string{"lib.py": "def pick(x):\n return x\n", "test_loop.py": prefix + "def test_loop():\n for x in values():\n  assert pick(x) in [1,2]\n", "test_a.py": prefix + "def test_first():\n assert pick(1)==1\n", "test_b.py": prefix + "def test_second():\n assert pick(2) in [1,2]\n"}
			if distinct {
				files["test_b.py"] = prefix + "def test_second():\n assert pick(2)==2\n"
			}
			r := scanRevisions(t, files, map[string]string{"test_loop.py": prefix + "def test_loop():\n for x in values():\n  assert pick(x) in [1,2,3]\n"}, "T309")
			if len(r.Groups) != 1 {
				t.Fatal(r.Run)
			}
			f := r.Groups[0].Findings[0]
			if (f.ReplayScope == "resolved-calls") == distinct || f.Witness.Value != "1" || !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == "test_b.py" }) {
				t.Fatalf("unexpected comparison %+v", f)
			}
		})
	}
}

func TestIterationShapes(t *testing.T) {
	files := map[string]string{
		"test_single.py": "import sys\ndef test_one():\n for k in sys.argv[1:]:\n  assert len(lookup(k))==1\n",
		"one.test.js":    `it("one",()=>{for(const k of keys()){expect(lookup(k)).toHaveLength(1)}})`,
		"list.rs":        `#[test] fn one(){for k in keys(){let xs: Vec<i32> = lookup(k); assert_eq!(xs.len(),1);}}`,
		"list_test.go": `package p
import (
	"os"
	"testing"
)
func TestOne(t *testing.T){for _,k:=range os.Args[1:]{if len(lookup(k))!=1{t.Fatal()}}}`,
	}
	scanRevisions(t, files, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if len(r.Groups) != 2 {
		t.Fatal(r.Groups)
	}
	if len(r.Run.Unsupported) < 2 {
		t.Fatalf("expected unsupported notices for js/rs, got %+v", r.Run.Unsupported)
	}
	for _, g := range r.Groups {
		if w := g.Findings[0].Witness; w.Type != "shape" || w.Value == "" {
			t.Fatal(w)
		}
	}
}

func TestOpaqueLoopInputAndResolvedCompanions(t *testing.T) {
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
	scanRevisions(t, files, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T309"}})
	if len(r.Groups) != 1 {
		t.Fatal(r.Groups)
	}
	f := r.Groups[0].Findings[0]
	linked := slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == "palette/specific_test.go" })
	if linked || f.ReplayScope != "loop" || f.Witness.Type != "member" {
		t.Fatal(f)
	}
}

func TestNonemptyCollectionsClearT621(t *testing.T) {
	files := map[string]string{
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
		"test_iter.py": `import sys

def rows():
    yield 1
    yield 2

def test_generator():
    for x in rows():
        assert x > 0

def test_dynamic():
    for x in sys.argv[1:]:
        assert x > 0
`,
	}
	scanRevisions(t, files, files)
	want := []string{"test_dynamic"}
	for _, workers := range []int{1, 6} {
		r := scanCurrent(t, engine.Options{Rules: []string{"T621"}, Workers: workers})
		if len(r.Run.Unsupported) < 2 {
			t.Fatalf("expected unsupported notices for ts/rs, got %+v", r.Run.Unsupported)
		}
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
