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
