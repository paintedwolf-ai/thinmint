package resolve

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// What one part of the source touches does not take more work because more files
// use the same variable or the same name.
func TestTouchesBesideManyUses(t *testing.T) {
	work := func(files int) (shared, local float64) {
		source := map[string]string{
			"go.mod": "module ex.com/m\n",
			"a.go":   "package m\n\nvar table = map[string]int{}\n\nfunc set(k string) { table[k] = 1 }\n",
			"b.go":   "package m\n\nfunc own() {\n\ttable := map[string]int{}\n\ttable[\"a\"] = 1\n}\n",
		}
		for i := range files {
			source[fmt.Sprintf("a%d_test.go", i)] = fmt.Sprintf("package m\n\nfunc use%d() {\n\ttable[\"k\"] = %d\n\tset(\"a\")\n\tif table[\"k\"] != %d {\n\t\tpanic(table)\n\t}\n}\n\nfunc other%d() {\n\ttable := 1\n\t_ = table\n}\n", i, i, i, i)
		}
		p := project(t, nil, source)
		ask := func(file, name string) float64 {
			tree, _ := p.Tree(file)
			fn := tree.Root().All(syntax.PartItems)[slices.IndexFunc(tree.Root().All(syntax.PartItems), func(n syntax.Node) bool { return n.Name() == name })]
			got := p.Touches(fn)
			if name != "own" && (len(got.Writes) != 1 || got.Writes[0].Name != "table") || name == "own" && len(got.Writes) != 0 {
				t.Errorf("%s writes %v", name, got.Writes)
			}
			return testing.AllocsPerRun(5, func() { p.Touches(fn) })
		}
		return ask("a.go", "set"), ask("b.go", "own")
	}
	fewShared, fewLocal := work(20)
	manyShared, manyLocal := work(200)
	if manyShared > 1.5*fewShared || manyLocal > 1.5*fewLocal {
		t.Errorf("a shared variable takes %.0f and then %.0f allocations, a local one %.0f and then %.0f", fewShared, manyShared, fewLocal, manyLocal)
	}
}

// Every place that reads a table gets the calls that received it, except the one
// around the place itself, whichever place is asked first.
func TestTableReadInManyPlaces(t *testing.T) {
	t.Parallel()
	source := map[string]string{"t.py": "rows = [1, 2]\ndef first():\n    take(rows)  #1\ndef second():\n    rows  #2\nkept = [3]\nkept  #3\n"}
	for _, order := range [][]string{{"#1", "#2", "#1"}, {"#2", "#1", "#2"}} {
		p := project(t, nil, source)
		for _, mark := range order {
			c, ok := p.Constant(at(t, p, "t.py", mark, "rows"))
			if !ok || len(c.Items) != 2 || len(c.Shared) != 1 {
				t.Errorf("%v: at %s: %v, %d items, received by %d calls", order, mark, ok, len(c.Items), len(c.Shared))
			}
		}
		if c, ok := p.Constant(at(t, p, "t.py", "#3", "kept")); !ok || len(c.Shared) != 0 {
			t.Errorf("a list that no call gets: %v, received by %d calls", ok, len(c.Shared))
		}
	}
}
