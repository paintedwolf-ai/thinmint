package lower

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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

func TestScalarStores(t *testing.T) {
	for path, files := range map[string]map[string]string{
		"slot_test.go": {
			"slot.go": `package slot
type Box struct { items []int }
func New(items []int) *Box { return &Box{items:items} }
func (b *Box) Set(n int) { b.items[0]=n }`,
			"slot_test.go": `package slot
import "testing"

"github.com/paintedwolf-ai/thinmint/internal/graph"
"github.com/paintedwolf-ai/thinmint/internal/language"
"github.com/paintedwolf-ai/thinmint/internal/syntax"
func TestSet(t *testing.T){
 data:=[]int{0}
 box:=New(data)
 n:=5
 box.Set(n)
 if data[0]!=n { t.Error() }
 previous:=data[0]
 if data[0]!=previous { t.Error() }
 box.Set(n)
 if data[0]!=previous { t.Error() }
 data[0]=n
 if data[0]!=n { t.Error() }
}`,
		},
		"test_box.py": {
			"box.py": `class Box:
    def __init__(self, label, items):
        self.label = label
        self.items = items
`,
			"test_box.py": `from box import Box

def test_label():
    label = 'blue'
    items = [1]
    box = Box(label, items)
    assert box.label == label
    previous = box.label
    assert box.label == previous
    other = Box(label, items)
    assert other.label == previous
    box.label = label
    assert box.label == label
`,
		},
	} {
		t.Run(path, func(t *testing.T) {
			test := lowerFiles(t, files, path)
			if len(test.Checks) != 4 {
				t.Fatalf("checks: %+v", test.Checks)
			}
			for i, c := range test.Checks {
				if len(c.Operands) != 2 {
					t.Fatalf("check %d: %+v", i, c)
				}
				got, want := c.Operands[0], c.Operands[1]
				switch i {
				case 0: // production wrote the input
					if got == want || got.Unknown || got.Type != want.Type || !slices.Contains(got.Deps, want) {
						t.Errorf("stored value %+v, input %p", got, want)
					}
				case 1, 3: // alias of a read, or a direct assignment in the test
					if got != want {
						t.Errorf("lost alias at check %d: %p != %p", i, got, want)
					}
				case 2: // two separate production writes of the same input
					if got == want || got.Unknown || want.Unknown {
						t.Errorf("separate stores: %+v, %+v", got, want)
					}
				}
			}
		})
	}
}

func TestStoredCollectionReads(t *testing.T) {
	for _, tc := range []struct{ field, argument, read string }{
		{"{'names': [name]}", "name", "box.info['names'][0]"},
		{"name", "local", "box.info['name']"},
	} {
		g := lowerFiles(t, map[string]string{
			"box.py": "class Box:\n    def __init__(self, name, data):\n        self.info = " + tc.field + "\n        self.data = data\n",
			"test_box.py": `from box import Box

def test_info():
    name = 'blue'
    local = {'name': name}
    data = [0]
    box = Box(` + tc.argument + `, data)
    actual = ` + tc.read + `
    assert actual == name
    assert actual == ` + tc.read + `
`,
		}, "test_box.py")
		if len(g.Checks) != 2 || len(g.Checks[0].Operands) != 2 || len(g.Checks[1].Operands) != 2 {
			t.Fatalf("%s: checks %+v", tc.read, g.Checks)
		}
		output, input := g.Checks[0].Operands[0], g.Checks[0].Operands[1]
		if output == input || output.Unknown || output.Type != input.Type {
			t.Errorf("%s: output %+v, input %p", tc.read, output, input)
		}
		if again := g.Checks[1].Operands; again[0] != output || again[1] != output {
			t.Errorf("%s: read changed from %p to %p, %p", tc.read, output, again[0], again[1])
		}
	}
}

func TestWritesAfterCollectionAssignment(t *testing.T) {
	for _, tc := range []struct{ kind, want string }{
		{"[]int", always},
		{"map[int]int", always},
		{"[1]int", maybe},
	} {
		body := "a:=" + tc.kind + "{0:0}\nb:=a\nb[0]=1\nb[0]=2\nif a[0]==2 {return}"
		if got := returned(testOf(t, "go", body, "")); got != tc.want {
			t.Errorf("%s: returns %s, want %s", tc.kind, got, tc.want)
		}
	}
}

func TestNestedCollectionCopies(t *testing.T) {
	const rest = `type Config struct{ Port int }
type Pair [2]int
type List []int
type Alias = [2]int
type Ptr = *Pair
type Double = Ptr
type Slice = []int`
	for _, tc := range []struct{ literal, field, copied string }{
		{"[]Config{{Port:1}}", ".Port", maybe},
		{"[]Config{Config{Port:1}}", ".Port", maybe},
		{"[][1]int{{1}}", "[0]", maybe},
		{"[]Pair{{1}}", "[0]", maybe},
		{"[]Alias{{1}}", "[0]", maybe},
		{"[]Ptr{{1}}", "[0]", always},
		{"[]Double{{1}}", "[0]", always},
		{"[]Slice{{1}}", "[0]", always},
		{"[]*Pair{{1}}", "[0]", always},
		{"[]List{{1}}", "[0]", always},
		{"map[int]Config{0:{Port:1}}", ".Port", maybe},
		{"[]external.Config{{Port:1}}", ".Port", maybe},
		{"[]*Config{{Port:1}}", ".Port", always},
		{"[][]int{{1}}", "[0]", always},
		{"[]map[int]int{{0:1}}", "[0]", always},
		{"map[int][]int{0:{1}}", "[0]", always},
	} {
		t.Run(tc.literal, func(t *testing.T) {
			check := func(setup, write, read, want string) {
				t.Helper()
				write += tc.field
				for _, changes := range []string{write + "=2", write + "=3\n" + write + "=2"} {
					body := "rows:=" + tc.literal + "\n" + setup + changes + "\nif " + read + tc.field + "==2 {return}"
					if got := returned(testOf(t, "go", body, rest)); got != want {
						t.Errorf("returns %s, want %s:\n%s", got, want, body)
					}
				}
			}
			check("", "rows[0]", "rows[0]", always)
			check("row:=rows[0]\n", "row", "rows[0]", tc.copied)
			check("row:=rows[0]\nrows=nil\n", "row", "row", always)
		})
	}
}

func TestRetainedCollectionStorage(t *testing.T) {
	for _, tc := range []struct{ imports, typ, literal, member, want string }{
		{"import \"sort\"", "sort.IntSlice", "{1}", "[0]", maybe},
		{"", "map[int]int", "{0:1}", "[0]", always},
		{"", "[]int", "{1}", "[0]", always},
		{"", "[1]int", "{1}", "[0]", never},
		{"", "Entry", "{N:1}", ".N", never},
	} {
		for _, prior := range []string{"", "h" + tc.member + "=3\n"} {
			store := "package store\n" + tc.imports + "\ntype Entry struct{ N int }\ntype Store struct{data " + tc.typ + "}\nfunc New(h " + tc.typ + ")*Store{return &Store{data:h}}\n"
			body := "h:=" + tc.typ + tc.literal + "\n" + prior + "s:=New(h)\ns.Apply()\nif h" + tc.member + "==2{return}"
			for _, action := range []struct{ operation, want string }{
				{"_=s.data" + tc.member, never},
				{"s.data" + tc.member + "=2", tc.want},
			} {
				g := lowerFiles(t, map[string]string{
					"store.go":      store + "func(s *Store) Apply(){" + action.operation + "}",
					"store_test.go": "package store\nimport \"testing\"\n" + tc.imports + "\nfunc TestApply(t *testing.T){\n" + body + "\n}",
				}, "store_test.go")
				if got := returned(g); got != action.want {
					t.Errorf("%s returns %s, want %s:\n%s", action.operation, got, action.want, body)
				}
			}
		}
	}
}

func TestBoundStoreRetainsReceiver(t *testing.T) {
	for _, tc := range []struct{ receiver, source, change, call, target string }{
		{"*Box", "box", "box = next", "set", "other"},
		{"*Box", "ptr", "ptr = &next", "set", "items"},
		{"*Box", "ptr", "box = next", "set", "other"},
		{"Box", "box", "box = next", "set", "items"},
		{"Box", "ptr", "box = next", "set", "items"},
		{"*Box", "ptr", "ptr.items = other", "set", "other"},
		{"*Box", "ptr", "ptr.items = other", "ptr.Set", "other"},
		{"Box", "ptr", "ptr.items = other", "set", "items"},
		{"Box", "ptr", "ptr.items = other", "ptr.Set", "other"},
	} {
		for _, watch := range []string{"items", "other"} {
			want := never
			if watch == tc.target {
				want = always
			}
			g := lowerFiles(t, map[string]string{
				"box.go": `package box
type Box struct{ items []int }
func New(items []int) Box { return Box{items:items} }
func (b ` + tc.receiver + `) Set(n int) { b.items[0]=n }`,
				"box_test.go": `package box
import "testing"

"github.com/paintedwolf-ai/thinmint/internal/graph"
"github.com/paintedwolf-ai/thinmint/internal/language"
"github.com/paintedwolf-ai/thinmint/internal/syntax"
func TestBound(t *testing.T){
 items, other := []int{0}, []int{0}
 box, next := New(items), New(other)
 ptr := &box
 _, _ = ptr, next
 set := ` + tc.source + `.Set
 set(1)
 ` + tc.change + `
 ` + tc.call + `(2)
 if ` + watch + `[0]==2 {return}
}`,
			}, "box_test.go")
			if got := returned(g); got != want {
				t.Errorf("%+v watching %s returns %s, want %s", tc, watch, got, want)
			}
		}
	}
}

func TestImplicitIndexBounds(t *testing.T) {
	w := knowledge{maker: &maker{about: make(map[*graph.Value]about)}, kinds: kinds{rules: &language.Rules{}}}
	elem := &graph.Value{}
	pair := func(n int) *graph.Value {
		key := &graph.Value{}
		w.about[key] = about{literal: &syntax.LiteralValue{Form: "number", Value: strconv.Itoa(n), Complete: true}}
		return &graph.Value{Kind: pairKind, Args: []*graph.Value{key, elem}}
	}
	parts, _ := w.parts(&graph.Value{Args: []*graph.Value{pair(math.MaxInt - 1), elem, elem, pair(math.MaxInt), elem, pair(2), elem}})
	if !parts[1].known || parts[1].key != w.slotKey("number", strconv.Itoa(math.MaxInt)) || parts[2].known || parts[4].known || !parts[6].known || parts[6].key != w.slotKey("number", "3") {
		t.Errorf("placement after explicit indices: %+v", parts)
	}
}

func TestFreshSequenceLength(t *testing.T) {
	const rest = `type Pair [2]int
type Alias = Pair
type Items []int
type Table map[int]int`
	for _, tc := range []struct{ expr, want string }{
		{"[2]int{}", always},
		{"Pair{1}", always},
		{"Alias{1:7}", always},
		{"[0x2]int{}", always},
		{"Items{5, 6}", always},
		{"Items{5}", never},
		{"Items{2:7}", maybe},
		{"Table{2:7}", maybe},
		{"external.Items{5, 6}", maybe},
	} {
		if got := returned(testOf(t, "go", "xs := "+tc.expr+"\nif len(xs)==2 {return}", rest)); got != tc.want {
			t.Errorf("%s: returns %s, want %s", tc.expr, got, tc.want)
		}
	}
}
