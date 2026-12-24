package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

func lowerSingleFile(t *testing.T, path, src string) *graph.Test {
	t.Helper()
	surface, ok := language.ForPath(path)
	if !ok {
		t.Fatalf("no surface for %s", path)
	}
	tree, err := syntax.Parse(path, surface, []byte(src))
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	set := frameworks.Builtin()
	l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
	tests, _, err := l.File(tree)
	if err != nil {
		t.Fatalf("lower %s: %v", path, err)
	}
	if len(tests) != 1 {
		t.Fatalf("got %d tests, want 1", len(tests))
	}
	return tests[0]
}

// TestNestedMemberInvalidationAndCycles verifies that mutating or passing an
// outer object invalidates nested members (including through cycles), while an
// untouched sibling object or non-mutating helper retains its known value.
func TestNestedMemberInvalidationAndCycles(t *testing.T) {
	t.Run("nested_member_invalidated_by_unresolved_call", func(t *testing.T) {
		gt := lowerSingleFile(t, "test_effect.py", `
class Inner:
    pass

class Outer:
    pass

def test_nested():
    inner = Inner()
    inner.x = 1
    outer = Outer()
    outer.inner = inner
    untouched = Inner()
    untouched.x = 2
    mutate(outer)
    assert inner.x == 1
    assert untouched.x == 2
`)
		if len(gt.Checks) != 2 {
			t.Fatalf("got %d checks, want 2", len(gt.Checks))
		}
		if !gt.Checks[0].Operands[0].Unknown {
			t.Fatalf("expected inner.x to become unknown after mutate(outer), got %+v", gt.Checks[0].Operands[0])
		}
		if gt.Checks[1].Operands[0].Unknown {
			t.Fatalf("expected untouched.x to remain known, got unknown %+v", gt.Checks[1].Operands[0])
		}
	})

	t.Run("cyclic_nested_members_terminate_and_invalidate", func(t *testing.T) {
		gt := lowerSingleFile(t, "test_effect.py", `
class Node:
    pass

def test_cycle():
    a = Node()
    b = Node()
    a.x = 1
    b.x = 2
    a.next = b
    b.next = a
    mutate(a)
    assert a.x == 1
    assert b.x == 2
`)
		if len(gt.Checks) != 2 {
			t.Fatalf("got %d checks, want 2", len(gt.Checks))
		}
		if !gt.Checks[0].Operands[0].Unknown {
			t.Fatalf("expected a.x to become unknown after mutate(a)")
		}
		if !gt.Checks[1].Operands[0].Unknown {
			t.Fatalf("expected b.x to become unknown through cycle a.next = b")
		}
	})

	t.Run("direct_mutated_helper_preserves_nested_member", func(t *testing.T) {
		gt := lowerSingleFile(t, "test_effect.py", `
class Inner:
    pass

class Outer:
    pass

def touch(o):
    o.flag = True

def test_direct_member_write():
    inner = Inner()
    inner.x = 1
    outer = Outer()
    outer.inner = inner
    touch(outer)
    assert inner.x == 1
`)
		if len(gt.Checks) != 1 {
			t.Fatalf("got %d checks, want 1", len(gt.Checks))
		}
		if gt.Checks[0].Operands[0].Unknown {
			t.Fatalf("expected inner.x to stay known when touch(o) only writes o.flag")
		}
	})

	t.Run("go_copied_struct_invalidates_inner_pointer_without_invalidating_copy_field", func(t *testing.T) {
		gt := lowerSingleFile(t, "effect_test.go", `package p
import "testing"
type Inner struct{ X int }
type Outer struct{ Y int; In *Inner }
func TestCopiedStruct(t *testing.T) {
	in := &Inner{X: 1}
	out := Outer{Y: 2, In: in}
	mutate(out)
	if in.X != 1 { t.Fatal("x") }
	if out.Y != 2 { t.Fatal("y") }
}
`)
		if len(gt.Checks) < 2 {
			t.Fatalf("got %d checks, want >= 2", len(gt.Checks))
		}
		if !gt.Checks[0].Operands[0].Unknown {
			t.Fatalf("expected in.X to become unknown via copied struct pointer field, got %+v", gt.Checks[0].Operands[0])
		}
		if gt.Checks[1].Operands[0].Unknown {
			t.Fatalf("expected out.Y on copied struct to remain known, got unknown %+v", gt.Checks[1].Operands[0])
		}
	})
}
