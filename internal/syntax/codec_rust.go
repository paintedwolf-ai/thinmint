package syntax

import (
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

// rustName reads an identifier. r#type and type name one thing.
func rustName(l literal) ([]piece, bool) {
	return []piece{{text: strings.TrimPrefix(l.text, "r#")}}, true
}

// rustChar reads a character. b'a' is a number, since its type is u8.
func rustChar(l literal) ([]piece, bool) {
	out, ok := rustText(l)
	if !ok || l.text[0] != 'b' {
		return out, ok
	}
	if len(out[0].text) != 1 {
		return nil, false
	}
	return []piece{{text: strconv.Itoa(int(out[0].text[0])), form: "number"}}, true
}

// rustText reads a string. Byte strings and C strings are bytes.
func rustText(l literal) ([]piece, bool) {
	s := strings.TrimLeft(l.text, "bc")
	form := ""
	if len(s) < len(l.text) {
		form = "bytes"
	}
	if r, raw := strings.CutPrefix(s, "r"); raw {
		n := strings.IndexByte(r, '"') + 1
		if n == 0 || len(r) < 2*n {
			return nil, false
		}
		return []piece{{text: strings.ReplaceAll(r[n:len(r)-n], "\r\n", "\n"), form: form}}, true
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
	return []piece{{text: b.String(), form: form}}, true
}

var rustSuffixes = []string{"u8", "i8", "u16", "i16", "u32", "i32", "u64", "i64", "u128", "i128", "usize", "isize", "f32", "f64"}

// rustNumber gives the exact value, so 0x10, 1_6 and 16u8 are equal.
func rustNumber(l literal) ([]piece, bool) {
	t := strings.ReplaceAll(l.text, "_", "")
	for _, x := range rustSuffixes {
		if r, ok := strings.CutSuffix(t, x); ok && !(x[0] == 'f' && strings.HasPrefix(t, "0x")) {
			t = r
			break
		}
	}
	if len(t) > 1 && t[0] == '0' && strings.IndexByte("xob", t[1]) >= 0 {
		v, ok := new(big.Int).SetString(t, 0)
		if !ok {
			return nil, false
		}
		return []piece{{text: v.String()}}, true
	}
	// Rat writes any exponent out, so a source must not ask for a huge one.
	if i := strings.IndexAny(t, "eE"); i >= 0 {
		if e, err := strconv.Atoi(t[i+1:]); err != nil || e > 400 || e < -400 {
			return nil, false
		}
	}
	v, ok := new(big.Rat).SetString(t)
	if !ok {
		return nil, false
	}
	return []piece{{text: v.RatString()}}, true
}
