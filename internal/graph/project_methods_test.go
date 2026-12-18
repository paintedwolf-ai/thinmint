package graph

import (
	"slices"
	"testing"
)

func TestProjectMethodResolution(t *testing.T) {
	build := func(t *testing.T, files map[string]string) map[string]*Test {
		t.Helper()
		idx := &Index{}
		tracked := map[string]bool{}
		for path, src := range files {
			tracked[path] = true
			if err := idx.Add(path, []byte(src)); err != nil {
				t.Fatalf("Add(%s): %v", path, err)
			}
		}
		out := map[string]*Test{}
		idx.Tests(tracked, func(tt *Test) {
			out[tt.Name] = tt
		})
		return out
	}

	hasTarget := func(tt *Test, callName string) bool {
		for _, op := range tt.Operations {
			if op.Name == callName && op.Target != "" && op.Production {
				return true
			}
		}
		return false
	}

	t.Run("python constructed imported and inherited", func(t *testing.T) {
		tests := build(t, map[string]string{
			"cart.py": `class BaseCart:
    def label(self):
        return "base"

class Cart(BaseCart):
    def add(self, item, qty):
        return qty
    def total(self):
        return 1
`,
			"test_cart.py": `from cart import Cart

def test_resolved():
    cart = Cart()
    cart.add("a", 1)
    assert cart.total() == 1
    assert cart.label() == "base"

def test_reassigned():
    cart = Cart()
    cart = other()
    assert cart.total() == 1

def test_patched():
    cart = Cart()
    cart.total = lambda: 1
    assert cart.total() == 1

def test_unknown_origin():
    cart = make_cart()
    assert cart.total() == 1
`,
		})
		resolved := tests["test_resolved"]
		if resolved == nil {
			t.Fatal("missing test_resolved")
		}
		for _, call := range []string{"cart.add", "cart.total", "cart.label"} {
			if !hasTarget(resolved, call) {
				t.Errorf("expected %s to resolve to production method, ops=%+v", call, resolved.Operations)
			}
		}
		if slices.Contains(resolved.Reasons, "unresolved qualified call") {
			t.Errorf("unexpected unresolved qualified call in test_resolved: %v", resolved.Reasons)
		}
		for _, name := range []string{"test_reassigned", "test_patched", "test_unknown_origin"} {
			tt := tests[name]
			if tt == nil {
				t.Fatalf("missing %s", name)
			}
			if hasTarget(tt, "cart.total") {
				t.Errorf("%s: cart.total should remain unresolved", name)
			}
		}
	})

	t.Run("go struct literal receiver", func(t *testing.T) {
		tests := build(t, map[string]string{
			"cmd.go": `package cli
type Command struct{}
func (c *Command) AddCommand(sub *Command) {}
func (c *Command) Name() string { return "root" }
`,
			"cmd_test.go": `package cli
import "testing"
func TestCommand(t *testing.T) {
	c := &Command{}
	c.AddCommand(&Command{})
	if c.Name() != "root" {
		t.Fatal("bad")
	}
}
func TestReassigned(t *testing.T) {
	c := &Command{}
	c = other()
	if c.Name() != "root" {
		t.Fatal("bad")
	}
}
`,
		})
		if !hasTarget(tests["TestCommand"], "c.AddCommand") || !hasTarget(tests["TestCommand"], "c.Name") {
			for _, op := range tests["TestCommand"].Operations {
				t.Logf("go op: name=%q target=%q prod=%v unk=%v", op.Name, op.Target, op.Production, op.Unknown)
			}
			t.Errorf("expected Go methods to resolve")
		}
		if hasTarget(tests["TestReassigned"], "c.Name") {
			t.Errorf("reassigned Go receiver should remain unresolved")
		}
	})

	t.Run("typescript exported class", func(t *testing.T) {
		tests := build(t, map[string]string{
			"cart.ts": `export class Cart {
  total() { return 1; }
}
`,
			"cart.test.ts": `import { test, expect } from "vitest";
import { Cart } from "./cart";
test("resolved", () => {
  const cart = new Cart();
  expect(cart.total()).toBe(1);
});
`,
		})
		if !hasTarget(tests["resolved"], "cart.total") {
			for _, op := range tests["resolved"].Operations {
				t.Logf("ts op: name=%q target=%q prod=%v unk=%v", op.Name, op.Target, op.Production, op.Unknown)
			}
			t.Errorf("expected TS cart.total to resolve")
		}
	})

	t.Run("ambiguous class stays unknown", func(t *testing.T) {
		tests := build(t, map[string]string{
			"a.go": `package dup
type Box struct{}
func (b *Box) Val() int { return 1 }
`,
			"b.go": `package dup
type Box struct{}
func (b *Box) Val() int { return 2 }
`,
			"dup_test.go": `package dup
import "testing"
func TestDup(t *testing.T) {
	b := &Box{}
	if b.Val() != 1 { t.Fatal() }
}
`,
		})
		if hasTarget(tests["TestDup"], "b.Val") {
			t.Errorf("ambiguous b.Val should stay unresolved")
		}
	})

	t.Run("java static statement call and multi-package disambiguation", func(t *testing.T) {
		tests := build(t, map[string]string{
			"src/main/java/a/Tax.java": "package a;\npublic class Tax { public static int thrice(int x) { return x * 3; } }\n",
			"src/main/java/b/Tax.java": "package b;\npublic class Tax { public static int thrice(int x) { return x * 4; } }\n",
			"src/test/java/c/AmbTest.java": `package c;
import org.junit.jupiter.api.Test;
class AmbTest {
  @Test void ambiguous() { Tax.thrice(2); }
}
`,
			"src/test/java/d/ImpTest.java": `package d;
import a.Tax;
import org.junit.jupiter.api.Test;
class ImpTest {
  @Test void imported() { Tax.thrice(2); }
}
`,
		})
		if hasTarget(tests["AmbTest.ambiguous"], "Tax.thrice") {
			t.Errorf("ambiguous Tax.thrice without import should stay unresolved")
		}
		if !hasTarget(tests["ImpTest.imported"], "Tax.thrice") {
			t.Errorf("imported Tax.thrice statement call should resolve, ops=%+v", tests["ImpTest.imported"].Operations)
		}
	})

	t.Run("go var and new(Cart) resolve", func(t *testing.T) {
		tests := build(t, map[string]string{
			"cart.go": "package shop\ntype Cart struct{}\nfunc (c *Cart) Add(n int) {}\nfunc (c *Cart) Total() int { return 2 }\n",
			"cart_test.go": `package shop
import "testing"
func TestVarCart(t *testing.T) {
	var c Cart
	c.Add(2)
	if c.Total() != 2 { t.Fatal("bad") }
}
func TestNewCart(t *testing.T) {
	c := new(Cart)
	c.Add(2)
	if c.Total() != 2 { t.Fatal("bad") }
}
`,
		})
		for _, name := range []string{"TestVarCart", "TestNewCart"} {
			if !hasTarget(tests[name], "c.Add") || !hasTarget(tests[name], "c.Total") {
				t.Errorf("%s: expected c.Add and c.Total to resolve, ops=%+v", name, tests[name].Operations)
			}
		}
	})

	t.Run("interface with two implementations stays unknown", func(t *testing.T) {
		tests := build(t, map[string]string{
			"src/main/java/shop/Store.java":     "package shop;\npublic interface Store { int count(); }\n",
			"src/main/java/shop/MemStore.java":  "package shop;\npublic class MemStore implements Store { public int count() { return 1; } }\n",
			"src/main/java/shop/DiskStore.java": "package shop;\npublic class DiskStore implements Store { public int count() { return 2; } }\n",
			"src/test/java/shop/StoreTest.java": `package shop;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;
class StoreTest {
  @Test void iface() { Store s = getStore(); assertEquals(1, s.count()); }
}
`,
		})
		if hasTarget(tests["StoreTest.iface"], "s.count") {
			t.Errorf("interface Store s.count should stay unresolved")
		}
	})
}
