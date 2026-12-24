package main

import (
	"fmt"
	"slices"
	"testing"
)

func TestInstanceMethodReceiver(t *testing.T) {
	idle := []string{"T409", "T702"}
	for _, tc := range []struct {
		name, call string
		want       []string
		unresolved bool
	}{
		{"direct", "shelf.mark(2)", nil, false},
		{"stored", "write = shelf.mark; write(2)", nil, false},
		{"stored other", "write = other.mark; write(2)", idle, false},
		{"captured", "obj = shelf; write = obj.mark; obj = other; write(2)", nil, false},
		{"selected on class", "Shelf.mark(shelf, 2)", nil, false},
		{"reordered", "write = Shelf.mark; write(n=2, target=shelf)", nil, false},
		{"reordered other", "write = Shelf.mark; write(n=2, target=other)", idle, false},
		{"read", "inspect = shelf.read; inspect()", idle, false},
		{"static", "edit = Shelf.set_value; edit(shelf)", nil, false},
		{"static independent", "edit = Shelf.set_value; edit(other)", []string{"T409"}, false},
		{"class method", "edit = Shelf.update; edit(shelf)", nil, true},
		{"spread", "write = Shelf.mark; write(*[shelf, 2])", nil, true},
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
			if d.Checks != 1 || d.Skipped || d.Unresolved != tc.unresolved {
				t.Fatalf("expected one active check, unresolved=%v, got %+v", tc.unresolved, d)
			}
			for _, id := range []string{"T409", "T702"} {
				if hasRule(rep, id) != slices.Contains(tc.want, id) {
					t.Errorf("%s: want rules %v, diagnostic=%+v", id, tc.want, d)
				}
			}
		})
	}
}
