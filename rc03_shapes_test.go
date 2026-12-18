package main

import (
	"testing"
)

func TestRC03DiagnosticCallShapes(t *testing.T) {
	t.Run("discarded call on locally constructed tracked receiver", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"cart.py":      "class Cart:\n    def __init__(self):\n        self.items = []\n    def add(self, x):\n        self.items.append(x)\n    def total(self):\n        return sum(self.items)\n",
			"test_cart.py": "from cart import Cart\n\ndef test_state():\n    c = Cart()\n    c.add(2)\n    assert c.total() == 2\n",
		})
		b := r.Breakdown()
		var found bool
		for _, d := range b.Affected {
			for _, c := range d.Causes {
				if c.Shape != nil && c.Shape.Result == "discarded" && c.Shape.Receiver == "local" && c.Shape.CalleeTracked {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected discarded local tracked call shape in diagnostics, got %+v", b.Affected)
		}
	})

	t.Run("call on unknown parameter is parameter and untracked", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"test_fix.py": "def test_fix(ext):\n    ext.do_work()\n    assert ext.ready()\n",
		})
		b := r.Breakdown()
		var found bool
		for _, d := range b.Affected {
			for _, c := range d.Causes {
				if c.Shape != nil && c.Shape.Result == "discarded" && c.Shape.Receiver == "parameter" && !c.Shape.CalleeTracked {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected discarded parameter untracked call shape, got %+v", b.Affected)
		}
	})

	t.Run("call on unknown fixture is fixture and untracked", func(t *testing.T) {
		r := lossScan(t, nil, map[string]string{
			"test_fix.py": "def test_fix():\n    ext = unknown_factory()\n    ext.do_work()\n    assert ext.ready()\n",
		})
		b := r.Breakdown()
		var found bool
		for _, d := range b.Affected {
			for _, c := range d.Causes {
				if c.Shape != nil && c.Shape.Result == "discarded" && c.Shape.Receiver == "fixture" && !c.Shape.CalleeTracked {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected discarded fixture untracked call shape, got %+v", b.Affected)
		}
	})
}
