package syntax

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// rustName reads an identifier. r#type and type name one thing.
func rustName(l literal) ([]piece, bool) {
	return []piece{{text: strings.TrimPrefix(l.text, "r#")}}, true
}

// rustChar reads 'a' as the number of its character. The type of b'a' is u8.
func rustChar(l literal) ([]piece, bool) {
	out, ok := rustText(l)
	if !ok {
		return nil, false
	}
	text := out[0].text
	if l.text[0] == 'b' && len(text) == 1 {
		return []piece{{text: strconv.Itoa(int(text[0])), number: "integer", typ: rustPrimitives + "u8"}}, true
	}
	r, size := utf8.DecodeRuneInString(text)
	return []piece{{text: strconv.Itoa(int(r)), number: "character"}}, l.text[0] == '\'' && size > 0 && size == len(text)
}

// rustText reads a string. Byte strings and C strings are bytes.
func rustText(l literal) ([]piece, bool) {
	s := strings.TrimLeft(l.text, "bc")
	form, typ := "", rustPrimitives+"str"
	if len(s) < len(l.text) {
		form, typ = "bytes", ""
	}
	if r, raw := strings.CutPrefix(s, "r"); raw {
		n := strings.IndexByte(r, '"') + 1
		if n == 0 || len(r) < 2*n {
			return nil, false
		}
		return []piece{{text: strings.ReplaceAll(r[n:len(r)-n], "\r\n", "\n"), form: form, typ: typ}}, true
	}
	if len(s) < 2 {
		return nil, false
	}
	s = strings.ReplaceAll(s[1:len(s)-1], "\r\n", "\n")
	const letters = `nrt0\'"`
	var b strings.Builder
	for s != "" {
		before, after, escaped := strings.Cut(s, `\`)
		b.WriteString(before)
		if !escaped {
			break
		}
		if after == "" {
			return nil, false
		}
		c := after[0]
		s = after[1:]
		switch at := strings.IndexByte(letters, c); {
		case at >= 0:
			b.WriteByte("\n\r\t\x00\\'\""[at])
		case c == '\n': // the space that begins the next line is not part of the text
			s = strings.TrimLeft(s, " \t\r\n")
		case c == 'x' && len(s) >= 2:
			v, err := strconv.ParseUint(s[:2], 16, 8)
			if err != nil {
				return nil, false
			}
			b.WriteByte(byte(v))
			s = s[2:]
		case c == 'u':
			digits, rest, closed := strings.Cut(strings.TrimPrefix(s, "{"), "}")
			v, err := strconv.ParseUint(strings.ReplaceAll(digits, "_", ""), 16, 32)
			if !closed || err != nil || !utf8.ValidRune(rune(v)) {
				return nil, false
			}
			b.WriteRune(rune(v))
			s = rest
		default:
			return nil, false
		}
	}
	return []piece{{text: b.String(), form: form, typ: typ}}, true
}

var rustSuffixes = []string{"u8", "i8", "u16", "i16", "u32", "i32", "u64", "i64", "u128", "i128", "usize", "isize", "f32", "f64"}

// The full names of the built-in types start with this.
const rustPrimitives = "std::primitive::"

// rustNumber gives the exact value of an integer, so 0x10, 1_6 and 16 are equal.
func rustNumber(l literal) ([]piece, bool) {
	t, typ := strings.ReplaceAll(l.text, "_", ""), ""
	for _, x := range rustSuffixes {
		if r, ok := strings.CutSuffix(t, x); ok && !(x[0] == 'f' && strings.HasPrefix(t, "0x")) {
			t, typ = r, x
			break
		}
	}
	p := piece{number: "integer"}
	if typ != "" {
		p.typ = rustPrimitives + typ
	}
	if v, ok := integer(t, false); ok && !strings.HasPrefix(typ, "f") {
		p.text = v
		return []piece{p}, true
	}
	p.number = "real"
	size := 64
	if typ == "f32" {
		size = 32
	}
	f, err := strconv.ParseFloat(t, size)
	if err != nil {
		return []piece{p}, false
	}
	p.text = written(f)
	return []piece{p}, true
}
