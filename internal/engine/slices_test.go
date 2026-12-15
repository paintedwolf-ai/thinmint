package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSliceIdentityAndUncertainty(t *testing.T) {
	for path, source := range map[string]string{
		"calc_test.go":  "package calc\nfunc TestX(t *testing.T){a:=input(2); b:=a; if b!=expected(3){t.Fatal()}}",
		"test_calc.py":  "def test_x():\n    a=input(2)\n    b=a\n    assert b==expected(3)\n",
		"calc.test.js":  "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.test.ts":  "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.test.tsx": "test('x',()=>{ const a=input(2);const b=a;expect(b).toBe(expected(3)) })",
		"calc.rs":       "#[test] fn x(){let a=input(2);let b=a;assert_eq!(b,expected(3));}",
	} {
		t.Run(path, func(t *testing.T) {
			idx := &graph.Index{}
			if err := idx.Add(path, []byte(source)); err != nil {
				t.Fatal(err)
			}
			tests := idx.Lowerer(nil)(path)
			if len(tests) != 1 || len(tests[0].Checks) != 1 {
				t.Fatalf("declarations: %+v", tests)
			}
			c := tests[0].Checks[0]
			a := newArena()
			n := a.wrap(c)
			for key, want := range map[string][]string{"actual_slice": {"input"}, "expected_slice": {"expected"}, "slice": {"input", "expected"}} {
				s := n.Fields[key].(*node)
				ops := s.Fields["operations"].([]*node)
				if len(ops) != len(want) || !s.Incomplete["operations"] || a.fact("call_free", []any{s}) != query.False {
					t.Fatalf("%s, calls=%d, partial=%v", key, len(ops), s.Incomplete)
				}
				for i, name := range want {
					op := ops[i].Data.(*graph.Operation)
					if op.Name != name || a.wrap(op) != ops[i] {
						t.Errorf("%s: unexpected origin %s", key, op.Name)
					}
				}
			}
		})
	}
}

func TestSliceBoundsAndCycles(t *testing.T) {
	a := newArena()
	x := &graph.Value{Kind: "join", Unknown: true}
	x.Deps = []*graph.Value{x, x}
	s := a.project(&graph.Check{}, "all", []*graph.Value{x})
	if len(s.Fields["values"].([]*node)) != 1 || a.fact("call_free", []any{s}) != query.Unknown {
		t.Fatal("unknown cycle lost")
	}
	roots := make([]*graph.Value, 4097)
	for i := range roots {
		roots[i] = &graph.Value{Kind: "number", Raw: "1"}
	}
	s = a.project(&graph.Check{}, "all", roots)
	if !a.sliceLimit || !s.Incomplete["leaves"] || a.fact("call_free", []any{s}) != query.Unknown {
		t.Fatal("truncated graph treated as complete")
	}
}
