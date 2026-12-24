package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
)

func TestSliceIdentityAndUncertainty(t *testing.T) {
	for path, source := range map[string]string{
		"calc_test.go":  "package calc; import \"testing\"\nfunc TestX(t *testing.T){a:=input(2); b:=a; if b!=expected(3){t.Fatal()}}",
		"test_calc.py":  "def test_x():\n    a=input(2)\n    b=a\n    assert b==expected(3)\n",
		"calc.test.js":  "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.test.ts":  "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.test.tsx": "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.rs":       "#[test] fn x(){let a=input(2);let b=a;assert_eq!(b,expected(3));}",
	} {
		t.Run(path, func(t *testing.T) {
			idx := index.New(nil, nil)
			if err := idx.Add(path, []byte(source)); err != nil {
				t.Fatal(err)
			}
			open := idx.Open()
			endIfWaiting(t, path)
			tests := open.Tests(path)
			if len(tests) != 1 || len(tests[0].Checks) != 1 {
				t.Fatalf("declarations: %+v", tests)
			}
			c := tests[0].Checks[0]
			a := newArena()
			n := a.wrap(c)
			slice := n.Fields["slice"].(*node)
			got := slice.Fields["operations"].([]*node)
			want := []string{"input", "expected"}
			if len(got) != len(want) || !slice.Incomplete["operations"] {
				t.Fatalf("calls=%d, partial=%v", len(got), slice.Incomplete)
			}
			for i, name := range want {
				op := got[i].Data.(*graph.Operation)
				if op.Name != name || a.wrap(op) != got[i] {
					t.Errorf("unexpected origin %s", op.Name)
				}
			}
		})
	}
}

func TestSliceBoundsAndCycles(t *testing.T) {
	a := newArena()
	x := &graph.Value{Kind: "join", Unknown: true}
	x.Deps = []*graph.Value{x, x}
	s := a.project(&graph.Check{}, []*graph.Value{x})
	if len(s.Fields["values"].([]*node)) != 1 || len(s.Fields["operations"].([]*node)) != 0 || !s.Incomplete["operations"] {
		t.Fatal("unknown cycle lost")
	}
	roots := make([]*graph.Value, 4097)
	for i := range roots {
		roots[i] = &graph.Value{Kind: "number", Raw: "1"}
	}
	s = a.project(&graph.Check{}, roots)
	if !a.sliceLimit || !s.Incomplete["leaves"] || !s.Incomplete["operations"] {
		t.Fatal("truncated graph treated as complete")
	}
}
