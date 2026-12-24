package syntax

import "testing"

// A star before an element applies to its entire expression. A star in a
// call's arguments changes what the call receives, not how many rows it gives.
func TestPythonSpreadGrouping(t *testing.T) {
	for _, expr := range []string{"load()", "obj.items", "items[i]", "items[i, j]", "source().items", "source(*args).items[i]", "items + more"} {
		for _, spread := range []string{"", "*"} {
			for _, element := range []string{expr, "(" + expr + ")"} {
				src := "rows = [" + spread + element + "]\n"
				tree := surfaceTree(t, "py", src)
				places(t, tree, tree.Root())
				rows := tree.Root().One(PartItems).One(PartValues)
				entries := rows.All(PartEntries)
				if len(entries) != 1 {
					t.Fatalf("%s: got %d entries", src, len(entries))
				}
				e := entries[0]
				value := e.One(PartValue)
				if !value.Valid() || tree.Source(value.Span()) != expr || (e.Attr(AttrSpread) == "list") != (spread != "") {
					t.Errorf("%s: want value %q with prefix %q, got %s", src, expr, spread, grouped(e))
				}
			}
		}
	}
}

// A spread inside a child expression never unpacks the child itself.
func TestPythonSpreadBoundaries(t *testing.T) {
	for _, c := range []struct {
		expr   string
		spread bool
		inner  Kind
	}{
		{"*source().items,", true, ""},
		{"(*source().items,)", true, ""},
		{"{*source().items}", true, ""},
		{"[outer(*source())]", false, Argument},
		{"[(*source(),)]", false, Entry},
		{"[[f(*args) for args in groups]]", false, Argument},
		{"[(f(*args) for args in groups)]", false, Argument},
	} {
		tree := surfaceTree(t, "py", "rows = "+c.expr+"\n")
		places(t, tree, tree.Root())
		rows := tree.Root().One(PartItems).One(PartValues)
		e := rows.One(PartEntries)
		if !e.Valid() || (e.Attr(AttrSpread) == "list") != c.spread {
			t.Errorf("%s: want outer spread %t, got %s", c.expr, c.spread, grouped(rows))
			continue
		}
		if c.inner != "" && !has(e.One(PartValue), func(n Node) bool {
			return n.Kind() == c.inner && n.Attr(AttrSpread) == "list"
		}) {
			t.Errorf("%s lost the spread inside its %s", c.expr, c.inner)
		}
	}
}
