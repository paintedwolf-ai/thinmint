package engine

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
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
			endIfWaiting(t, open, path)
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

func TestRustSharedReferenceProjectionAndUncertainty(t *testing.T) {
	lower := func(t *testing.T, src string) *graph.Test {
		t.Helper()
		idx := index.New(nil, nil)
		if err := idx.Add("mem_test.rs", []byte(src)); err != nil {
			t.Fatal(err)
		}
		open := idx.Open()
		endIfWaiting(t, open, "mem_test.rs")
		tests := open.Tests("mem_test.rs")
		if len(tests) != 1 {
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		return tests[0]
	}

	t.Run("membership single shared borrow projects expected while preserving raw operand", func(t *testing.T) {
		gt := lower(t, "#[test] fn f() { let xs = [1, 2]; assert!(xs.contains(&1)); }")
		if len(gt.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(gt.Checks))
		}
		c := gt.Checks[0]
		if c.Operands[1].Raw != "&1" {
			t.Fatalf("raw operand changed: got %q, want %q", c.Operands[1].Raw, "&1")
		}
		a := newArena()
		cn := a.wrap(c)
		rawOps := cn.Fields["operands"].([]*node)
		if rawOps[1].Data.(*graph.Value).Raw != "&1" {
			t.Fatalf("wrapped operands[1] lost raw borrow: %q", rawOps[1].Data.(*graph.Value).Raw)
		}
		exp := cn.Fields["expected"].(*node).Data.(*graph.Value)
		subj := cn.Fields["subject"].(*node).Data.(*graph.Value)
		if exp.Kind != "number" || exp.Raw != "1" {
			t.Fatalf("expected projected literal 1, got %s %q", exp.Kind, exp.Raw)
		}
		if got := a.fact("same_value", []any{a.wrap(subj.Args[0]), a.wrap(exp)}); got != query.True {
			t.Fatalf("same_value(element, projected expected) = %v, want True", got)
		}
	})

	t.Run("non-membership equality does not unwrap shared borrow", func(t *testing.T) {
		gt := lower(t, "#[test] fn f() { let x = 1; assert_eq!(&x, &1); }")
		if len(gt.Checks) != 1 {
			t.Fatalf("expected 1 check, got %d", len(gt.Checks))
		}
		a := newArena()
		cn := a.wrap(gt.Checks[0])
		subj := cn.Fields["subject"].(*node).Data.(*graph.Value)
		exp := cn.Fields["expected"].(*node).Data.(*graph.Value)
		if subj.Raw != "&x" || exp.Raw != "&1" {
			t.Fatalf("non-membership check unwrapped borrow: got %q and %q", subj.Raw, exp.Raw)
		}
		if got := a.fact("same_value", []any{a.wrap(subj), a.wrap(exp)}); got != query.Unknown {
			t.Fatalf("same_value(&x, &1) on assert_eq = %v, want Unknown", got)
		}
	})

	for name, src := range map[string]string{
		"mutable borrow": "#[test] fn f() { let xs = [1, 2]; assert!(xs.contains(&mut 1)); }",
		"double borrow":  "#[test] fn f() { let xs = [1, 2]; assert!(xs.contains(&&1)); }",
		"deref borrow":   "#[test] fn f() { let xs = [1, 2]; let p = &1; assert!(xs.contains(&*p)); }",
		"call borrow":    "#[test] fn f() { let xs = [1, 2]; assert!(xs.contains(&pick())); }",
	} {
		t.Run("unsupported membership shape "+name+" stays unknown", func(t *testing.T) {
			gt := lower(t, src)
			if len(gt.Checks) != 1 {
				t.Fatalf("expected 1 check, got %d", len(gt.Checks))
			}
			a := newArena()
			cn := a.wrap(gt.Checks[0])
			subj := cn.Fields["subject"].(*node).Data.(*graph.Value)
			exp := cn.Fields["expected"].(*node).Data.(*graph.Value)
			if got := a.fact("same_value", []any{a.wrap(subj.Args[0]), a.wrap(exp)}); got != query.Unknown {
				t.Fatalf("same_value for %s = %v, want Unknown", name, got)
			}
		})
	}

	t.Run("borrowed loop source projects element dependency while preserving raw guard", func(t *testing.T) {
		gt := lower(t, "#[test] fn f() { let source = [2, 3]; for key in &source { assert!(source.contains(key)); } }")
		if len(gt.Loops) != 1 || len(gt.Checks) != 1 {
			t.Fatalf("loops=%d checks=%d", len(gt.Loops), len(gt.Checks))
		}
		l, c := gt.Loops[0], gt.Checks[0]
		if l.Guard.Raw != "&source" {
			t.Fatalf("loop guard lost raw borrow: got %q", l.Guard.Raw)
		}
		if !slices.Contains(l.Element.Deps, c.Operands[0]) {
			t.Fatalf("loop element deps %+v do not reference borrowed source %+v", l.Element.Deps, c.Operands[0])
		}
	})

	t.Run("by-value loop with borrowed membership item projects expected to loop element", func(t *testing.T) {
		gt := lower(t, "#[test] fn f() { let source = [2, 3]; for key in source { assert!(source.contains(&key)); } }")
		if len(gt.Loops) != 1 || len(gt.Checks) != 1 {
			t.Fatalf("loops=%d checks=%d", len(gt.Loops), len(gt.Checks))
		}
		l, c := gt.Loops[0], gt.Checks[0]
		if c.Operands[1].Raw != "&key" {
			t.Fatalf("raw operand changed: got %q", c.Operands[1].Raw)
		}
		a := newArena()
		exp := a.wrap(c).Fields["expected"].(*node).Data.(*graph.Value)
		if exp != l.Element {
			t.Fatalf("expected did not project to loop element: got %+v, want %+v", exp, l.Element)
		}
	})

	t.Run("unsupported loop shape mutable borrow does not bind original source", func(t *testing.T) {
		gt := lower(t, "#[test] fn f() { let mut source = [2, 3]; let other = [2, 3]; for key in &mut source { assert!(other.contains(key)); } }")
		if len(gt.Loops) != 1 || len(gt.Checks) != 1 {
			t.Fatalf("loops=%d checks=%d", len(gt.Loops), len(gt.Checks))
		}
		l := gt.Loops[0]
		var sourceVal *graph.Value
		for _, v := range gt.Values {
			if v != nil && v.Kind == "collection" {
				sourceVal = v
				break
			}
		}
		if sourceVal == nil {
			t.Fatal("expected lowered source collection value")
		}
		if slices.Contains(l.Element.Deps, sourceVal) {
			t.Fatalf("mutable borrow loop unexpectedly bound element dep to original source %+v", sourceVal)
		}
	})

	t.Run("unsupported loop shape iter method does not bind source", func(t *testing.T) {
		gt := lower(t, "#[test] fn f() { let source = [2, 3]; for key in source.iter() { assert!(source.contains(key)); } }")
		if len(gt.Loops) != 1 || len(gt.Checks) != 1 {
			t.Fatalf("loops=%d checks=%d", len(gt.Loops), len(gt.Checks))
		}
		l, c := gt.Loops[0], gt.Checks[0]
		if slices.Contains(l.Element.Deps, c.Operands[0]) {
			t.Fatalf("iter() loop unexpectedly bound element dep to source")
		}
	})

	t.Run("graph-only boundary double shared borrow projects only one layer", func(t *testing.T) {
		// Rust's &&[i32; 2] does not implement IntoIterator; verify the one-layer
		// SharedReferenceTarget contract directly on a lowered double borrow.
		gt := lower(t, "#[test] fn f() { let xs = [2, 3]; let rr = &&xs; assert_eq!((*rr).len(), 2); }")
		var doubleBorrow *graph.Value
		for _, v := range gt.Values {
			if v != nil && v.Raw == "&&xs" {
				doubleBorrow = v
				break
			}
		}
		if doubleBorrow == nil {
			t.Fatal("expected lowered &&xs value")
		}
		proj := graph.SharedReferenceTarget(doubleBorrow)
		if proj == nil || proj.Raw != "&xs" {
			t.Fatalf("SharedReferenceTarget(&&xs) = %+v, want one-layer &xs", proj)
		}
	})
}
