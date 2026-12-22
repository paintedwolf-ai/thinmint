package main

import "testing"

func TestRC05ReceiverStateConfinement(t *testing.T) {
	t.Run("python stateful counter without assertion reports T702", func(t *testing.T) {
		for state, want := range map[string]bool{
			"self.count = self.count + qty": true,
			// append is not declared in the project, so what it does is unknown.
			"self.count.append(qty)": false,
		} {
			r := lossScan(t, nil, map[string]string{
				"cart.py":      "class Cart:\n    def __init__(self):\n        self.count = 0\n    def add(self, qty):\n        " + state + "\n    def total(self):\n        return self.count\n",
				"test_cart.py": "from cart import Cart\n\ndef test_no_check():\n    c = Cart()\n    c.add(2)\n    c.total()\n",
			})
			if r.Run.Unresolved != 0 {
				t.Fatalf("%s: expected 0 unresolved tests, got %d (causes=%v)", state, r.Run.Unresolved, r.Run.Unknowns.Causes)
			}
			if got := hasRule(r, "T702"); got != want {
				t.Fatalf("%s: T702 = %v, want %v", state, got, want)
			}
		}
	})

	t.Run("python stateful cart control is complete and quiet", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"cart.py":      "class Cart:\n    def __init__(self):\n        self.items = []\n    def add(self, qty):\n        self.items.append(qty)\n    def total(self):\n        return sum(self.items)\n",
			"test_cart.py": "from cart import Cart\n\ndef test_control():\n    c = Cart()\n    c.add(2)\n    assert c.total() == 2\n",
		})
		if r.Run.Unresolved != 0 {
			t.Fatalf("expected 0 unresolved tests, got %d (causes=%v)", r.Run.Unresolved, r.Run.Unknowns.Causes)
		}
		if len(r.Groups) != 0 {
			t.Fatalf("expected quiet control, got %d groups", len(r.Groups))
		}
	})

	t.Run("receiver passed to unresolved helper stays unresolved", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"cart.py":      "class Cart:\n    def __init__(self):\n        self.items = []\n    def add(self, qty):\n        self.items.append(qty)\n    def total(self):\n        return sum(self.items)\n",
			"test_cart.py": "from cart import Cart\n\ndef test_escaped():\n    c = Cart()\n    helper(c)\n    c.add(2)\n    assert c.total() == 2\n",
		})
		if r.Run.Unresolved == 0 {
			t.Fatalf("expected test with unresolved helper(c) to stay unresolved")
		}
	})

	t.Run("java stateful cart control is complete and quiet", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"src/main/java/shop/Cart.java": `package shop;
import java.util.*;
public class Cart {
  private final List<Integer> items = new ArrayList<>();
  public void add(int qty) { items.add(qty); }
  public int total() { int s = 0; for (int q : items) s += q; return s; }
}
`,
			"src/test/java/shop/CartTest.java": `package shop;
import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.*;
class CartTest {
  @Test void control() { Cart c = new Cart(); c.add(2); assertEquals(2, c.total()); }
}
`,
		})
		if r.Run.Unresolved != 0 {
			t.Fatalf("expected 0 unresolved tests in Java stateful control, got %d (causes=%v)", r.Run.Unresolved, r.Run.Unknowns.Causes)
		}
		if len(r.Groups) != 0 {
			t.Fatalf("expected quiet Java control, got %d groups", len(r.Groups))
		}
	})

	t.Run("go stateful cart control is complete and quiet", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"cart.go": `package shop
type Cart struct { items []int }
func (c *Cart) Add(qty int) { c.items = append(c.items, qty) }
func (c *Cart) Total() int { s := 0; for _, q := range c.items { s += q }; return s }
`,
			"cart_test.go": `package shop
import "testing"
func TestCart(t *testing.T) {
	var c Cart
	c.Add(2)
	if c.Total() != 2 { t.Fatal("bad") }
}
`,
		})
		if r.Run.Unresolved != 0 {
			t.Fatalf("expected 0 unresolved tests in Go stateful control, got %d (causes=%v)", r.Run.Unresolved, r.Run.Unknowns.Causes)
		}
		if len(r.Groups) != 0 {
			t.Fatalf("expected quiet Go control, got %d groups", len(r.Groups))
		}
	})
}
