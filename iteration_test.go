package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func scanCurrent(t *testing.T, opts engine.Options) *engine.Report {
	t.Helper()
	p := bundledPlanForTests(t)
	opts.Severity = "low"
	return mustScan(t, p, opts)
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
