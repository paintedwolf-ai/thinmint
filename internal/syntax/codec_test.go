package syntax

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// A codec gives the value that the program has, or says that it cannot.
func TestCodecs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		codec, source, want string
		ok                  bool
	}{
		{"js_string", `'a\'\x41\u{1F600}'`, "a'A\U0001F600", true},
		{"js_string", `"\uD83D\uDE00"`, "\U0001F600", true},
		{"js_string", `"\101"`, "A", true},
		{"js_string", `"\477"`, "'7", true}, // an octal escape ends before 256
		{"js_name", `'a b'`, "a b", true},
		{"js_name", "a", "a", true},
		{"jsx_text", "\n  a &amp; b\n  c\n", "a & b c", true},
		{"jsx_string", `"a &lt; b"`, "a < b", true},
		{"jsx_character", `&amp;`, "&", true},
		{"jsx_character", `&#65;`, "A", true},
		{"go_raw", "`\\n`", `\n`, true},
	} {
		pieces, ok := codecs[c.codec].read(literal{text: c.source})
		if ok != c.ok || len(pieces) != 1 || pieces[0].text != c.want {
			t.Errorf("%s of %s: got %+v, %v", c.codec, c.source, pieces, ok)
		}
	}
	for codec, source := range map[string]string{"js_string": `"\uD83D"`} {
		if pieces, ok := codecs[codec].read(literal{text: source}); ok {
			t.Errorf("%s of %s: got %+v, and it has no exact value", codec, source, pieces)
		}
	}
}

func TestJSTemplateCarriageReturn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		codec, source, want string
	}{
		{"js_template", "`a\rb`", "a\nb"},
		{"js_template", "`a\r\nb`", "a\nb"},
		{"js_template", "`a\\rb`", "a\rb"},
		{"js_text", "a\rb", "a\nb"},
		{"js_text", "a\\rb", "a\rb"},
	} {
		pieces, ok := codecs[c.codec].read(literal{text: c.source})
		if !ok || len(pieces) != 1 || pieces[0].text != c.want {
			t.Errorf("%s(%q): got %+v ok=%v, want %q", c.codec, c.source, pieces, ok, c.want)
		}
	}
	surface, ok := language.ForPath("a.js")
	if !ok {
		t.Fatal("missing js surface")
	}
	for name, tc := range map[string]struct {
		src  string
		want []string
	}{
		"bare cr template":        {"const x = `a\rb`;", []string{"a\nb"}},
		"escaped cr template":     {"const x = `a\\rb`;", []string{"a\rb"}},
		"bare cr with hole":       {"const x = `a\rb${y}c\rd`;", []string{"a\nb", "c\nd"}},
		"escaped cr with hole":    {"const x = `a\\rb${y}c\\rd`;", []string{"a\rb", "c\rd"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree, err := Parse("a.js", surface, []byte(tc.src))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			var got []string
			var walk func(Node)
			walk = func(n Node) {
				if n.Kind() == Literal {
					lv := n.Literal()
					if !lv.Complete {
						t.Fatalf("incomplete literal %+v", lv)
					}
					got = append(got, lv.Value)
				}
				for _, ch := range n.Children() {
					walk(ch)
				}
			}
			walk(tree.Root())
			if len(got) != len(tc.want) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("part[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// Two numbers are only equal if their value, kind and stated type are.
func TestNumberCodecs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ codec, source, value, number, typ string }{
		{"go_number", "0x1_0", "16", "integer", ""},
		{"go_number", "7", "7", "integer", ""},
		{"go_number", "7.0", "7", "real", ""},
		{"go_number", "1.50", "1.5", "real", ""},
		{"go_number", "0x1p-2", "0.25", "real", ""},
		{"go_number", "1e3", "1000", "real", ""},
		{"go_number", "12i", "12", "imaginary", ""},
		{"go_number", "1.5i", "1.5", "imaginary", ""},
		{"go_number", "0x10i", "16", "imaginary", ""},
		{"go_number", "1e3i", "1000", "imaginary", ""},
		{"go_rune", "'a'", "97", "character", ""},
		{"go_rune", "'i'", "105", "character", ""},
		{"go_rune", `'\''`, "39", "character", ""},
		{"python_number", "0x1_0", "16", "integer", ""},
		{"python_number", "9007199254740993", "9007199254740993", "integer", ""},
		{"python_number", "9007199254740993.0", "9007199254740992", "real", ""},
		{"python_number", "1.0", "1", "real", ""},
		{"python_number", "1e3", "1000", "real", ""},
		{"python_number", "1e999", "inf", "real", ""},
		{"python_number", "2j", "2", "imaginary", ""},
		{"python_number", "010j", "10", "imaginary", ""},
		{"js_number", "1", "1", "", ""},
		{"js_number", "1.0", "1", "", ""},
		{"js_number", "0x10", "16", "", ""},
		{"js_number", "1_000.5", "1000.5", "", ""},
		{"js_number", "9007199254740993", "9007199254740992", "", ""},
		{"js_number", "9007199254740993n", "9007199254740993", "integer", "bigint"},
		{"rust_number", "0o1_7", "15", "integer", ""},
		{"rust_number", "1u8", "1", "integer", "std::primitive::u8"},
		{"rust_number", "0x1f32", "7986", "integer", ""},
		{"rust_number", "1.50", "1.5", "real", ""},
		{"rust_number", "1f32", "1", "real", "std::primitive::f32"},
		{"rust_number", "0.1f32", "0.10000000149011612", "real", "std::primitive::f32"},
		{"rust_number", "1e3", "1000", "real", ""},
		{"rust_char", "'a'", "97", "character", ""},
		{"rust_char", `'\''`, "39", "character", ""},
		{"rust_char", "b'a'", "97", "integer", "std::primitive::u8"},
	} {
		pieces, ok := codecs[c.codec].decode(literal{text: c.source})
		if want := (piece{text: c.value, number: c.number, typ: c.typ}); !ok || len(pieces) != 1 || pieces[0] != want {
			t.Errorf("%s of %s: got %+v, %v", c.codec, c.source, pieces, ok)
		}
	}
	long := strings.Repeat("9", longestNumber+1)
	for codec, sources := range map[string][]string{
		"go_number":     {long, "NaN", "1e1000000000", "1e1000000000i", "1e-1000000"},
		"python_number": {long, "NaN", "nanj"},
		"js_number":     {long, "1e999", "NaN"},
		"rust_number":   {long, "1e999"},
		"rust_char":     {"'ab'", "b'ab'"},
	} {
		for _, source := range sources {
			if pieces, ok := codecs[codec].decode(literal{text: source}); ok {
				t.Errorf("%s of %.20s: got %+v, and its value is not known", codec, source, pieces)
			}
		}
	}
	if _, ok := codecs["go_number"].decode(literal{text: long[1:]}); !ok {
		t.Error("a number of the greatest length is not read")
	}
}

// A type that a number states is one the language has.
func TestStatedTypesAreKnown(t *testing.T) {
	t.Parallel()
	for file, sources := range map[string]map[string][]string{
		"x.js": {"js_number": {"1n"}},
		"x.rs": {"rust_number": {"1u8", "1i128", "1usize", "1f32"}, "rust_char": {"b'a'"}},
	} {
		surface, _ := language.ForPath(file)
		for codec, texts := range sources {
			for _, text := range texts {
				pieces, _ := codecs[codec].decode(literal{text: text})
				if typ := pieces[0].typ; typ == "" || surface.Rules.ValueTypes[typ] == nil {
					t.Errorf("%s: %s states the type %q, which value.types does not list", file, text, typ)
				}
			}
		}
	}
}

// Node-backed parses decode JSX character/string/text and Python string/bytes
// literals with exact completeness and form, keeping unsupported escapes incomplete.
func TestParsedLiteralCodecs(t *testing.T) {
	t.Parallel()
	type wantLit struct {
		value    string
		complete bool
		form     string
	}
	for _, tc := range []struct {
		name string
		path string
		src  string
		want []wantLit
	}{
		{"tsx_char_ref", "a.tsx", `const x = <p>&amp;</p>;`, []wantLit{{"&", true, "text"}}},
		{"jsx_char_ref", "a.jsx", `const x = <p>&lt;</p>;`, []wantLit{{"<", true, "text"}}},
		{"tsx_attr_string", "a.tsx", `const x = <div title="a &lt; b" />;`, []wantLit{{"a < b", true, "text"}}},
		{"tsx_attr_expr", "a.tsx", `const x = <div title={"a&amp;b"} />;`, []wantLit{{"a&amp;b", true, "text"}}},
		{"tsx_text_trim", "a.tsx", "const x = <p>\n  a &amp; b\n  c\n</p>;", []wantLit{{"a ", true, "text"}, {"&", true, "text"}, {" b c", true, "text"}}},
		{"py_escapes", "a.py", "x = \"a\\nb\\x41\"\n", []wantLit{{"a\nbA", true, "text"}}},
		{"py_raw", "a.py", "x = r\"a\\nb\"\n", []wantLit{{`a\nb`, true, "text"}}},
		{"py_bytes", "a.py", "x = b\"a\\x41\"\n", []wantLit{{"aA", true, "bytes"}}},
		{"py_bytes_non_ascii", "a.py", "x = b\"\\xff\"\n", []wantLit{{"\xff", true, "bytes"}}},
		{"py_text_non_ascii", "a.py", "x = \"\\xff\"\n", []wantLit{{"\u00ff", true, "text"}}},
		{"py_bytes_octal_non_ascii", "a.py", "x = b\"\\377\"\n", []wantLit{{"\xff", true, "bytes"}}},
		{"py_text_octal_non_ascii", "a.py", "x = \"\\377\"\n", []wantLit{{"\u00ff", true, "text"}}},
		{"py_raw_octal", "a.py", "x = r\"\\377\"\n", []wantLit{{`\377`, true, "text"}}},
		{"py_named_unicode_incomplete", "a.py", "x = \"\\N{LATIN SMALL LETTER A}\"\n", []wantLit{{"\\N{LATIN SMALL LETTER A}", false, "text"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			surface, ok := language.ForPath(tc.path)
			if !ok {
				t.Fatalf("no surface for %s", tc.path)
			}
			tree, err := Parse(tc.path, surface, []byte(tc.src))
			if err != nil {
				t.Fatalf("Parse(%s): %v", tc.path, err)
			}
			if tree.HasLoss() {
				t.Fatalf("Parse(%s) reported unexpected parse loss", tc.path)
			}
			var got []wantLit
			var walk func(Node)
			walk = func(n Node) {
				if n.Kind() == Literal {
					lv := n.Literal()
					got = append(got, wantLit{value: lv.Value, complete: lv.Complete, form: lv.Form})
				}
				for _, ch := range n.Children() {
					walk(ch)
				}
			}
			walk(tree.Root())
			if len(got) != len(tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("literal[%d] = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func pythonSurface(t *testing.T) *language.Surface {
	t.Helper()
	s, ok := language.ForPath("sample.py")
	if !ok {
		t.Fatal("missing python surface")
	}
	return s
}

func collectLiterals(t *testing.T, src string) []Node {
	t.Helper()
	tree, err := Parse("sample.py", pythonSurface(t), []byte(src))
	if err != nil {
		t.Fatalf("Parse(%q): %v", src, err)
	}
	var out []Node
	var walk func(Node)
	walk = func(n Node) {
		if n.Kind() == Literal {
			out = append(out, n)
		}
		for _, ch := range n.Children() {
			walk(ch)
		}
	}
	walk(tree.Root())
	return out
}

func TestPythonStringPhysicalNewlines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		src  string
		want string
		form string
	}{
		{"plain_lf", "x = \"\"\"a\nb\"\"\"\n", "a\nb", "text"},
		{"plain_crlf", "x = \"\"\"a\r\nb\"\"\"\r\n", "a\nb", "text"},
		{"plain_cr", "x = \"\"\"a\rb\"\"\"\r", "a\nb", "text"},
		{"single_triple_crlf", "x = '''a\r\nb'''\r\n", "a\nb", "text"},
		{"raw_lf", "x = r\"\"\"a\nb\"\"\"\n", "a\nb", "text"},
		{"raw_crlf", "x = r\"\"\"a\r\nb\"\"\"\r\n", "a\nb", "text"},
		{"raw_cr", "x = r\"\"\"a\rb\"\"\"\r", "a\nb", "text"},
		{"raw_literal_escapes", "x = r\"\"\"a\\r\\nb\"\"\"\n", `a\r\nb`, "text"},
		{"bytes_lf", "x = b\"\"\"a\nb\"\"\"\n", "a\nb", "bytes"},
		{"bytes_crlf", "x = b\"\"\"a\r\nb\"\"\"\r\n", "a\nb", "bytes"},
		{"bytes_cr", "x = b\"\"\"a\rb\"\"\"\r", "a\nb", "bytes"},
		{"raw_bytes_crlf", "x = rb\"\"\"a\r\nb\"\"\"\r\n", "a\nb", "bytes"},
		{"escaped_crlf", "x = \"\"\"a\\r\\nb\"\"\"\n", "a\r\nb", "text"},
		{"bytes_escaped_crlf", "x = b\"\"\"a\\r\\nb\"\"\"\n", "a\r\nb", "bytes"},
		{"escaped_cr_before_physical_crlf", "x = \"\"\"a\\r\r\nb\"\"\"\r\n", "a\r\nb", "text"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lits := collectLiterals(t, tc.src)
			if len(lits) != 1 {
				t.Fatalf("got %d literals, want 1", len(lits))
			}
			n := lits[0]
			lv := n.Literal()
			if !lv.Complete || lv.Value != tc.want || lv.Form != tc.form {
				t.Fatalf("got value=%q complete=%v form=%q, want value=%q complete=true form=%q",
					lv.Value, lv.Complete, lv.Form, tc.want, tc.form)
			}
			// Source byte span must preserve the exact physical bytes in tc.src.
			sp := n.Span()
			wantStart := strings.Index(tc.src, "= ") + 2
			wantEnd := len(tc.src) - len(tc.src[strings.LastIndexAny(tc.src, "\"'")+1:])
			if sp.Start != wantStart || sp.End != wantEnd {
				t.Fatalf("span %d..%d (%q), want %d..%d (%q)",
					sp.Start, sp.End, tc.src[sp.Start:sp.End], wantStart, wantEnd, tc.src[wantStart:wantEnd])
			}
		})
	}
}

func TestPythonFStringPhysicalNewlinesAndOffsets(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		src   string
		parts []string
	}{
		{"fstring_lf", "x = f\"\"\"a\n{y}\nb\"\"\"\n", []string{"a\n", "\nb"}},
		{"fstring_crlf", "x = f\"\"\"a\r\n{y}\r\nb\"\"\"\r\n", []string{"a\n", "\nb"}},
		{"fstring_cr", "x = f\"\"\"a\r{y}\rb\"\"\"\r", []string{"a\n", "\nb"}},
		{"rfstring_crlf", "x = rf\"\"\"a\r\n{y}\r\nb\"\"\"\r\n", []string{"a\n", "\nb"}},
		{"fstring_escaped_crlf", "x = f\"\"\"a\\r\\n{y}\\r\\nb\"\"\"\n", []string{"a\r\n", "\r\nb"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree, err := Parse("sample.py", pythonSurface(t), []byte(tc.src))
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.src, err)
			}
			var gotParts []string
			var holeSpan Span
			var walk func(Node)
			walk = func(n Node) {
				switch n.Kind() {
				case Literal:
					lv := n.Literal()
					if !lv.Complete {
						t.Fatalf("fragment %q incomplete", lv.Value)
					}
					gotParts = append(gotParts, lv.Value)
				case Name:
					if n.Name() == "y" {
						holeSpan = n.Span()
					}
				}
				for _, ch := range n.Children() {
					walk(ch)
				}
			}
			walk(tree.Root())
			if len(gotParts) != len(tc.parts) || gotParts[0] != tc.parts[0] || gotParts[1] != tc.parts[1] {
				t.Fatalf("fragments = %q, want %q", gotParts, tc.parts)
			}
			wantHole := strings.Index(tc.src, "{y}") + 1
			if holeSpan.Start != wantHole || holeSpan.End != wantHole+1 || tc.src[holeSpan.Start:holeSpan.End] != "y" {
				t.Fatalf("hole span %d..%d, want %d..%d (\"y\")",
					holeSpan.Start, holeSpan.End, wantHole, wantHole+1)
			}
		})
	}
}

func TestPythonFormatSpecPhysicalNewlines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		src      string
		want     []string
		wantHole bool
	}{
		{"nonraw_lf", "x = f\"\"\"{v:a\nb}\"\"\"\n", []string{"a\nb"}, false},
		{"nonraw_crlf", "x = f\"\"\"{v:a\r\nb}\"\"\"\r\n", []string{"a\nb"}, false},
		{"nonraw_cr", "x = f\"\"\"{v:a\rb}\"\"\"\r", []string{"a\nb"}, false},
		{"raw_lf", "x = rf\"\"\"{v:a\nb}\"\"\"\n", []string{"a\nb"}, false},
		{"raw_crlf", "x = rf\"\"\"{v:a\r\nb}\"\"\"\r\n", []string{"a\nb"}, false},
		{"raw_cr", "x = rf\"\"\"{v:a\rb}\"\"\"\r", []string{"a\nb"}, false},
		{"nonraw_nested_lf", "x = f\"\"\"{v:a\n{w}\nb}\"\"\"\n", []string{"a\n", "\nb"}, true},
		{"nonraw_nested_crlf", "x = f\"\"\"{v:a\r\n{w}\r\nb}\"\"\"\r\n", []string{"a\n", "\nb"}, true},
		{"nonraw_nested_cr", "x = f\"\"\"{v:a\r{w}\rb}\"\"\"\r", []string{"a\n", "\nb"}, true},
		{"raw_nested_crlf", "x = rf\"\"\"{v:a\r\n{w}\r\nb}\"\"\"\r\n", []string{"a\n", "\nb"}, true},
		{"raw_explicit_escapes", "x = rf\"\"\"{v:a\\r\\nb}\"\"\"\n", []string{`a\r\nb`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree, err := Parse("sample.py", pythonSurface(t), []byte(tc.src))
			if err != nil {
				t.Fatalf("Parse(%q): %v", tc.src, err)
			}
			wantStart := strings.Index(tc.src, ":")
			var got []string
			var specSpan, holeSpan Span
			var walk func(Node)
			walk = func(n Node) {
				if n.Span().Start == wantStart && specSpan.End == 0 {
					specSpan = n.Span()
				}
				if n.Kind() == Literal {
					lv := n.Literal()
					if !lv.Complete {
						t.Fatalf("format spec fragment %q incomplete", lv.Value)
					}
					got = append(got, lv.Value)
				}
				if n.Kind() == Name && n.Name() == "w" {
					holeSpan = n.Span()
				}
				for _, ch := range n.Children() {
					walk(ch)
				}
			}
			walk(tree.Root())
			if len(got) != len(tc.want) {
				t.Fatalf("spec literals = %q, want %q", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("spec literal[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
			wantEnd := strings.LastIndex(tc.src, "}")
			if specSpan.Start != wantStart || specSpan.End != wantEnd {
				t.Fatalf("spec span %d..%d (%q), want %d..%d (%q)",
					specSpan.Start, specSpan.End, tc.src[specSpan.Start:specSpan.End], wantStart, wantEnd, tc.src[wantStart:wantEnd])
			}
			if tc.wantHole {
				wantW := strings.Index(tc.src, "{w}") + 1
				if holeSpan.Start != wantW || holeSpan.End != wantW+1 || tc.src[holeSpan.Start:holeSpan.End] != "w" {
					t.Fatalf("nested hole span %d..%d, want %d..%d (\"w\")", holeSpan.Start, holeSpan.End, wantW, wantW+1)
				}
			}
		})
	}
}
