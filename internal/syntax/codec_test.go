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
		{"java_text", `"a\tb\101\uD83D\uDE00"`, "a\tbA\U0001F600", true},
		{"java_text", "\"\"\"\n    a\n      b\n    \"\"\"", "a\n  b\n", true},
		{"kotlin_name", "`a b`", "a b", true},
		{"csharp_text", `@"a\""b"`, `a\"b`, true},
		{"csharp_text", `"a\x41"`, "aA", true},
		{"csharp_text", `"\uD83D\uDE00"`, "\U0001F600", true},
		{"csharp_text", `@"\uD83D\uDE00"`, `\uD83D\uDE00`, true},
		{"csharp_text", "\"\"\"\n  a\\nb\n  \"\"\"", `a\nb`, true},
		{"kotlin_text", `"\u0041"`, "A", true},
		{"go_raw", "`\\n`", `\n`, true},
	} {
		pieces, ok := codecs[c.codec].read(literal{text: c.source})
		if ok != c.ok || len(pieces) != 1 || pieces[0].text != c.want {
			t.Errorf("%s of %s: got %+v, %v", c.codec, c.source, pieces, ok)
		}
	}
	for _, codec := range []string{"java_text", "kotlin_text", "csharp_text"} {
		if pieces, ok := codecs[codec].read(literal{text: `"\u{41}"`}); ok {
			t.Errorf("%s accepted a braced Unicode escape: %+v", codec, pieces)
		}
	}
	for codec, source := range map[string]string{"js_string": `"\uD83D"`, "java_text": `"\uD83D00DE00"`} {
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
		{"java_number", "0x1F_FFL", "8191", "integer", "long"},
		{"java_number", "017", "15", "integer", ""},
		{"java_number", "1L", "1", "integer", "long"},
		{"java_number", "0x1F", "31", "integer", ""},
		{"java_number", "1f", "1", "real", "float"},
		{"java_number", "017f", "17", "real", "float"},
		{"java_number", "0.1f", "0.10000000149011612", "real", "float"},
		{"java_number", "0.1", "0.1", "real", ""},
		{"java_number", "1D", "1", "real", "double"},
		{"java_number", "0x1p3", "8", "real", ""},
		{"java_number", "2147483648", "2147483648", "integer", ""},
		{"java_number", "0xFFFFFFFF", "-1", "integer", ""},
		{"java_number", "0x80000000", "-2147483648", "integer", ""},
		{"java_number", "0x7FFFFFFF", "2147483647", "integer", ""},
		{"java_number", "0xFFFFFFFFL", "4294967295", "integer", "long"},
		{"java_number", "0xFFFFFFFFFFFFFFFFL", "-1", "integer", "long"},
		{"java_character", "'a'", "97", "character", ""},
		{"java_character", `'\uD83D'`, "55357", "character", ""},
		{"java_character", `'\''`, "39", "character", ""},
		{"kotlin_number", "0xFFFFFFFF", "4294967295", "integer", ""},
		{"kotlin_number", "0", "0", "integer", ""},
		{"kotlin_number", "1L", "1", "integer", "kotlin.Long"},
		{"kotlin_number", "1u", "1", "integer", "kotlin.UInt"},
		{"kotlin_number", "5000000000u", "5000000000", "integer", "kotlin.ULong"},
		{"kotlin_number", "0xFFuL", "255", "integer", "kotlin.ULong"},
		{"kotlin_number", "1.5F", "1.5", "real", "kotlin.Float"},
		{"kotlin_character", `'\u0041'`, "65", "character", ""},
		{"ruby_number", "0b11", "3", "integer", ""},
		{"ruby_number", "1.0", "1", "real", ""},
		{"ruby_number", "2i", "2", "imaginary", ""},
		{"ruby_number", "1.50r", "1.5", "decimal", "::Rational"},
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
		{"php_number", "017", "15", "integer", ""},
		{"php_number", "9223372036854775808", "9223372036854775808", "real", ""},
	} {
		pieces, ok := codecs[c.codec].decode(literal{text: c.source})
		if want := (piece{text: c.value, number: c.number, typ: c.typ}); !ok || len(pieces) != 1 || pieces[0] != want {
			t.Errorf("%s of %s: got %+v, %v", c.codec, c.source, pieces, ok)
		}
	}
	long := strings.Repeat("9", longestNumber+1)
	for codec, sources := range map[string][]string{
		"go_number":      {long, "NaN", "1e1000000000", "1e1000000000i", "1e-1000000"},
		"python_number":  {long, "NaN", "nanj"},
		"js_number":      {long, "1e999", "NaN"},
		"java_number":    {long, "1e999", "1e39f", "1u", "0x1FFFFFFFF"},
		"java_character": {"'ab'"},
		"kotlin_number":  {long},
		"ruby_number":    {long},
		"rust_number":    {long, "1e999"},
		"rust_char":      {"'ab'", "b'ab'"},
		"php_number":     {long},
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
		"x.java": {"java_number": {"1L", "1f", "1d"}},
		"x.kt":   {"kotlin_number": {"1L", "1f", "1u", "1uL"}},
		"x.js":   {"js_number": {"1n"}},
		"x.rb":   {"ruby_number": {"1r"}},
		"x.rs":   {"rust_number": {"1u8", "1i128", "1usize", "1f32"}, "rust_char": {"b'a'"}},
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
