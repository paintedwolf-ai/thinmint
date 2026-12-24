package main

import (
	"fmt"
	"testing"
)

func TestInstanceMethodReceiver(t *testing.T) {
	for _, tc := range []struct {
		name, call      string
		idle, mayBeOpen bool
	}{
		{"direct", "shelf.mark(2)", false, false},
		{"stored", "write = shelf.mark; write(2)", false, false},
		{"stored other", "write = other.mark; write(2)", true, false},
		{"captured", "obj = shelf; write = obj.mark; obj = other; write(2)", false, false},
		{"selected on class", "Shelf.mark(shelf, 2)", false, false},
		{"reordered", "write = Shelf.mark; write(n=2, target=shelf)", false, false},
		{"reordered other", "write = Shelf.mark; write(n=2, target=other)", true, false},
		{"read", "inspect = shelf.read; inspect()", true, false},
		{"static", "edit = Shelf.set_value; edit(shelf)", false, false},
		{"static independent", "edit = Shelf.set_value; edit(other)", true, true},
		{"class method", "edit = Shelf.update; edit(shelf)", false, true},
		{"spread", "write = Shelf.mark; write(*[shelf, 2])", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := scanAllRules(t, map[string]string{
				"stock.py": `class Shelf:
    def mark(target, n):
        target.n = n

    def read(self):
        return self.n

    @staticmethod
    def set_value(item):
        item.n = 2

    @classmethod
    def update(cls, item):
        item.n = 2

def count(n):
    return n + 1
`,
				"test_stock.py": fmt.Sprintf(`from stock import Shelf, count

def test_stock():
    shelf = Shelf()
    other = Shelf()
    shelf.n = 0
    other.n = 0
    %s
    if shelf.n == 0:
        return
    assert count(1) == 2
`, tc.call),
			})
			d := requireDiagnostic(t, rep, "test_stock")
			if d.Checks != 1 || d.Skipped || d.Unresolved && !tc.mayBeOpen {
				t.Fatalf("expected one active check, got %+v", d)
			}
			if hasRule(rep, "T409") != tc.idle {
				t.Errorf("T409: want idle=%v, diagnostic=%+v", tc.idle, d)
			}
			// A dead check alone cannot establish T702 if a call may hide another.
			if (!tc.idle || !tc.mayBeOpen) && hasRule(rep, "T702") != tc.idle {
				t.Errorf("T702: want execution only=%v, diagnostic=%+v", tc.idle, d)
			}
		})
	}
}
