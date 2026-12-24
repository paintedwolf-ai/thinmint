package lower

import (
	"strings"
	"testing"
)

func TestWritesThroughStoredCollections(t *testing.T) {
	const goShelf = `type Shelf struct { items, spare []int }
func store(data []int) *Shelf { return &Shelf{items:data, spare:[]int{0}} }
func (s *Shelf) apply() { ACTION }`
	const pyShelf = `class Shelf:
    def __init__(self, data):
        self.items = data
        self.spare = [0]
    def apply(self):
        ACTION`
	const goRead = "data := []int{0}\ns := store(data)\ns.apply()\nif data[0] == 0 {return}"
	const pyRead = "data = [0]\ns = Shelf(data)\ns.apply()\nif data[0] == 0:\n    return"
	for _, tc := range []struct{ name, goAction, pyAction, want string }{
		{"stored", "s.items[0] = 1", "self.items[0] = 1", never},
		{"other field", "s.spare[0] = 1", "self.spare[0] = 1", always},
		{"replaced field", "s.items = []int{1}", "self.items = [1]", always},
		{"read", "_ = s.items[0]", "return self.items[0]", always},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, c := range []change{
				{surface: "go", changed: goRead, rest: strings.ReplaceAll(goShelf, "ACTION", tc.goAction)},
				{surface: "py", changed: pyRead, rest: strings.ReplaceAll(pyShelf, "ACTION", tc.pyAction)},
			} {
				if got := c.returns(t, c.changed, c.rest); got != tc.want {
					t.Errorf("%s returns %s, want %s", c.surface, got, tc.want)
				}
			}
		})
	}
}

func TestPossibleStorageKeepsBothPaths(t *testing.T) {
	for _, c := range []change{
		{surface: "go", rest: `type Box struct{ rows []int }
var use = enabled()
func newBox(rows []int) *Box {
    if use { return &Box{rows:rows} }
    return &Box{rows:[]int{1}}
}
func (b *Box) set() { b.rows[0] = 2 }`,
			changed: "xs := []int{1}\nb := newBox(xs)\nb.set()\nif xs[0]==1 { return }"},
		{surface: "py", rest: `class Box:
    def __init__(self, rows):
        if use:
            self.rows = rows
        else:
            self.rows = [1]
    def set(self):
        self.rows[0] = 2`,
			changed: "xs = [1]\nb = Box(xs)\nb.set()\nif xs[0]==1:\n    return"},
	} {
		if got := c.returns(t, c.changed, c.rest); got != maybe {
			t.Errorf("%s returns %s, want %s", c.surface, got, maybe)
		}
	}
}
