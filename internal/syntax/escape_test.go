package syntax

import (
	"slices"
	"strings"
	"testing"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func readRust(t *testing.T, left int, source string) *Draft {
	t.Helper()
	m, err := mappings["rs.yaml"]()
	if err != nil {
		t.Fatal(err)
	}
	c := &converter{mapping: m, source: []byte(source), left: &left, parser: ts.NewParser(), read: map[uintptr]bool{}, passed: map[uintptr]bool{}, claimed: map[uintptr]uintptr{}, listed: map[uintptr]bool{}}
	defer c.parser.Close()
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		t.Fatal(err)
	}
	root, err := c.parse(c.source)
	if err != nil {
		t.Fatal(err)
	}
	defer c.trees[0].Close()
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
			each(readRust(t, leastWork, source), func(*Draft) { n++ })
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
		root := readRust(t, left, source)
		each(root, func(d *Draft) {
			if d.Kind == Opaque {
				reasons = append(reasons, d.Attrs[AttrReason])
				if settle(d) {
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
