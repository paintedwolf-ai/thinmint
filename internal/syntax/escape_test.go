package syntax

import (
	"slices"
	"strings"
	"testing"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func readWith(t *testing.T, file string, left int, source string) *Draft {
	t.Helper()
	m, err := mappings[file]()
	if err != nil {
		t.Fatal(err)
	}
	c := &converter{mapping: m, source: []byte(source), budget: &parseBudget{work: left, bytes: arrayLimit}, parser: ts.NewParser()}
	defer c.parser.Close()
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		t.Fatal(err)
	}
	root, err := c.parse(c.source)
	if err != nil {
		t.Fatal(err)
	}
	return c.convert(root)[0]
}

func each(d *Draft, visit func(*Draft)) {
	visit(d)
	for _, children := range d.Parts {
		for _, x := range children {
			each(x, visit)
		}
	}
}

// A macro inside a macro is read once at each depth, whatever its tokens are.
func TestNestedMacrosGrowWithTheSource(t *testing.T) {
	t.Parallel()
	for _, around := range [][2]string{{"a!(", ")"}, {"a!((", ") if x)"}, {"a!(x => ", ")"}, {"a!(k: ", ", b)"}} {
		size := func(depth int) (n int) {
			source := "fn f() { " + strings.Repeat(around[0], depth) + "1" + strings.Repeat(around[1], depth) + "; }"
			each(readWith(t, "rs.yaml", leastWork, source), func(*Draft) { n++ })
			return n
		}
		if few, many := size(8), size(16); many > 3*few {
			t.Errorf("%s: %d nodes at depth 8 and %d at 16", around[0], few, many)
		}
	}
}

// Past the limit the tokens are kept, and nobody can take them for the whole.
func TestParsingAgainHasALimit(t *testing.T) {
	t.Parallel()
	const source = "fn f() { a!(1, g(2)); }"
	read := func(left int) (reasons []string) {
		root := readWith(t, "rs.yaml", left, source)
		each(root, func(d *Draft) {
			if d.Kind == Opaque {
				reasons = append(reasons, d.Attrs[AttrReason])
				if new(treeSize).settle(d) {
					t.Error("the tokens count as complete")
				}
			}
		})
		return reasons
	}
	if got := read(leastWork); got != nil {
		t.Errorf("within the limit: got %q", got)
	}
	if got := read(parseWork + len(source)); !slices.Contains(got, overWork) {
		t.Errorf("past the limit: got %q", got)
	}
}

func macroRows(t *testing.T, source string, work int) []*Draft {
	t.Helper()
	root := readWith(t, "rs.yaml", work, source)
	var rows []*Draft
	each(root, func(d *Draft) {
		if d.Kind == Loss || d.Attrs[AttrReason] == overWork {
			t.Fatalf("lost syntax at %+v", d.Span)
		}
		if d.Kind == Call && d.Attrs[AttrForm] == "macro" && d.Parts[PartCallee][0].Attrs[AttrText] == "rows" {
			rows = d.Parts[PartArguments]
		}
	})
	return rows
}

func TestRustSingleArrow(t *testing.T) {
	t.Parallel()
	for _, right := range []string{
		"choose::<A, B>(x >= y)",
		"|x, y| x >= y",
		"other!(a => b, c => d)",
		"match n { 0 => x, _ => y }",
		"show(\"=>\")",
		"/* => */ run()",
	} {
		rows := macroRows(t, "fn f() { rows!(key => "+right+"); }", leastWork)
		if len(rows) != 1 || rows[0].Kind != Argument {
			t.Fatalf("%s: expected one argument, got %v", right, rows)
		}
		got := rows[0].Parts[PartValue][0]
		if got.Kind != Opaque || len(got.Parts[PartInside]) != 2 {
			t.Errorf("%s: expected the two expressions of one arrow, got %+v", right, got)
		}
	}
}

// Recovery between consecutive opaque rows must leave the following call readable.
func TestRustOpaqueRows(t *testing.T) {
	t.Parallel()
	const row = "item => 1 { keep }, "
	source := "fn f() { rows!(first => (left) => end,   , " + strings.Repeat(row, 12) +
		"/* gap */ finish => work(), last => [nested] => tail); }"
	rows := macroRows(t, source, 150*parseWork)
	if len(rows) != 15 {
		t.Fatalf("got %d pieces", len(rows))
	}
	for i, d := range rows {
		if i == 13 {
			if d.Kind != Argument || len(d.Parts[PartValue]) != 1 {
				t.Fatal("lost the argument after the opaque rows")
			}
			if pair := d.Parts[PartValue][0].Parts[PartInside]; len(pair) != 2 || pair[1].Kind != Call {
				t.Error("lost the call after the opaque rows")
			}
			continue
		}
		want := []string{"item", "1", "keep"}
		switch i {
		case 0:
			want = []string{"first", "left", "end"}
		case len(rows) - 1:
			want = []string{"last", "nested", "tail"}
		}
		var got []string
		for _, part := range d.Parts[PartInside] {
			got = append(got, source[part.Span.Start:part.Span.End])
		}
		if d.Kind != Opaque || !slices.Equal(got, want) {
			t.Errorf("row %d: got %v with %q, want opaque with %q", i, d.Kind, got, want)
		}
	}
}
