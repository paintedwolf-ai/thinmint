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
		{surface: "go", rest: `type Box struct{ rows, other []int }
func enabled() bool
var use = enabled()
func newBox(rows []int) *Box {
    if use { return &Box{rows:rows, other:[]int{1}} }
    return &Box{rows:[]int{1}, other:[]int{1}}
}
func (b *Box) set() { b.rows[0] = 2 }`,
			changed: "xs := []int{1}\nb := newBox(xs)\nb.set()\nif xs[0]==1 { return }"},
		{surface: "py", rest: `class Box:
    def __init__(self, rows):
        if use:
            self.rows = rows
        else:
            self.rows = [1]
        self.other = [1]
    def set(self):
        self.rows[0] = 2`,
			changed: "xs = [1]\nb = Box(xs)\nb.set()\nif xs[0]==1:\n    return"},
	} {
		read := map[string]string{"go": "_ = b.rows[0]", "py": "return self.rows[0]"}[c.surface]
		receiver := map[string]string{"go": "b.", "py": "self."}[c.surface]
		for _, tc := range []struct{ action, want string }{
			{receiver + "rows[0] = 2", maybe}, {receiver + "other[0] = 2", always}, {read, always},
		} {
			rest := strings.Replace(c.rest, receiver+"rows[0] = 2", tc.action, 1)
			if got := c.returns(t, c.changed, rest); got != tc.want {
				t.Errorf("%s %s returns %s, want %s", c.surface, tc.action, got, tc.want)
			}
		}
	}
}

func TestProjectedCollectionStaysAliased(t *testing.T) {
	const storage = `type Rack struct{ items []int }
func newRack(items []int) *Rack {return &Rack{items:items}}`
	const py = `class Rack:
    def __init__(self, items):
        self.items = items`
	for _, tc := range []struct{ surface, storage, setup, read string }{
		{"go", storage, "data := []int{0}\nrack := newRack(data)\nview := rack.items\n", "if READ[0] == 0 {return}"},
		{"py", py, "data = [0]\nrack = Rack(data)\nview = rack.items\n", "if READ[0] == 0:\n    return"},
	} {
		for _, write := range []string{"data", "view"} {
			read := "view"
			if write == "view" {
				read = "data"
			}
			body := tc.setup + write + "[0] = 1\n" + strings.Replace(tc.read, "READ", read, 1)
			if got := returned(testOf(t, tc.surface, body, tc.storage)); got != never {
				t.Errorf("%s write through %s returns %s", tc.surface, write, got)
			}
		}
	}
}

func TestCollectionInsideTemporaryArgument(t *testing.T) {
	const py = `class Shelf:
    def __init__(self, nested):
        self.nested = nested
    def alter(self):
        self.nested[0][0] = 1`
	for _, arg := range []string{"(items,)", "[items]"} {
		for _, tc := range []struct{ arg, want string }{{arg, never}, {strings.Replace(arg, "items", "[0]", 1), always}} {
			body := "items = [0]\nshelf = Shelf(" + tc.arg + ")\nshelf.alter()\nif items[0] == 0:\n    return"
			if got := returned(testOf(t, "py", body, py)); got != tc.want {
				t.Errorf("argument %s returns %s, want %s", tc.arg, got, tc.want)
			}
		}
	}
}
