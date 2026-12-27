package syntax

import (
	"maps"
	"slices"
	"strings"
	"testing"

	ts "github.com/odvcencio/gotreesitter"
)

func readWith(t *testing.T, file string, left int, source string) *Draft {
	t.Helper()
	m, err := mappings[file]()
	if err != nil {
		t.Fatal(err)
	}
	c := &converter{mapping: m, source: []byte(source), budget: &parseBudget{work: left, bytes: arrayLimit}, parser: ts.NewParser(m.grammar.language)}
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

func TestRustLiteralReadings(t *testing.T) {
	t.Parallel()
	literals := []string{"42", "0xff_u8", "42i32", "true", `"text"`, `r#"raw"#`, "'x'", "0.25"}
	args := strings.Join(literals, ", ")
	const prefix = "fn f() {\n  rows!("
	source := prefix + args + "); }"
	// Allow precisely the file and one argument list.
	work := 2*parseWork + len(source) + len("f("+args+");")
	short := false
	each(readWith(t, "rs.yaml", work-1, source), func(d *Draft) {
		short = short || d.Kind == Opaque && d.Attrs[AttrReason] == overWork
	})
	if !short {
		t.Fatal("the argument wrapper exceeded its budget without leaving opaque tokens")
	}
	rows := macroRows(t, source, work)
	if len(rows) != len(literals) {
		t.Fatalf("got %d arguments", len(rows))
	}
	start := len(prefix)
	for i, row := range rows {
		if len(row.Parts[PartPattern]) != 1 {
			t.Fatalf("no unique pattern for %s", literals[i])
		}
		p := row.Parts[PartPattern][0]
		if p.Kind != Pattern || p.Attrs[AttrForm] != "value" || len(p.Parts[PartValue]) != 1 {
			t.Fatalf("expected a value pattern for %s, got %+v", literals[i], p)
		}
		x, y := row.Parts[PartValue][0], p.Parts[PartValue][0]
		want := Span{2, start - len("fn f() {\n") + 1, start, start + len(literals[i])}
		if x == y || x.Kind != Literal || y.Kind != Literal || !maps.Equal(x.Attrs, y.Attrs) ||
			x.Span != want || p.Span != want || y.Span != want {
			t.Errorf("%s at %+v: expression %+v, pattern %+v", literals[i], want, x, y)
		}
		start = want.End + 2
	}
}

func TestRustPatternAlternatives(t *testing.T) {
	t.Parallel()
	const src = "fn f() { rows!(-1 | 2, n if check(n)); }"
	rows := macroRows(t, src, leastWork)
	if len(rows) != 2 || len(rows[0].Parts[PartPattern]) != 1 || len(rows[1].Parts[PartTest]) != 1 {
		t.Fatalf("expected alternatives and a guarded pattern, got %v", rows)
	}
	p := rows[0].Parts[PartPattern][0]
	parts := p.Parts[PartParts]
	if p.Attrs[AttrForm] != "alternatives" || len(parts) != 2 ||
		len(parts[0].Parts[PartValue]) != 1 || len(parts[1].Parts[PartValue]) != 1 ||
		parts[0].Parts[PartValue][0].Attrs[AttrOps] != string(OpNeg) ||
		parts[1].Parts[PartValue][0].Kind != Literal || rows[1].Parts[PartTest][0].Kind != Call {
		t.Errorf("lost negation, alternative or guard in %+v", rows)
	}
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
