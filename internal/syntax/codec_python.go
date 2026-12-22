package syntax

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func children(n *ts.Node) []*ts.Node {
	var out []*ts.Node
	for i := range n.ChildCount() {
		out = append(out, n.Child(i))
	}
	return out
}

func textOf(n *ts.Node, source []byte) string {
	start, end := n.ByteRange()
	return string(source[start:end])
}

// integer reads digits whose base a prefix such as 0x states. Without one the
// base is 10, or 8 after a zero when octal is set.
func integer(text string, octal bool) (string, bool) {
	base, digits := 10, text
	if len(text) > 1 && text[0] == '0' {
		switch text[1] {
		case 'x':
			base, digits = 16, text[2:]
		case 'o':
			base, digits = 8, text[2:]
		case 'b':
			base, digits = 2, text[2:]
		case 'd':
			digits = text[2:]
		default:
			if octal {
				base, digits = 8, text[1:]
			}
		}
	}
	v, ok := new(big.Int).SetString(digits, base)
	if !ok {
		return "", false
	}
	return v.String(), true
}

// real writes a float so that it differs from every integer.
func real(text string) (string, bool) {
	f, err := strconv.ParseFloat(text, 64)
	if math.IsInf(f, 1) {
		return "inf", true // too large to hold, as 1e1000
	}
	if err != nil {
		return "", false
	}
	v := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(v, ".e") {
		v += ".0"
	}
	return v, true
}

func pythonNumber(l literal) ([]piece, bool) {
	text := strings.ToLower(strings.ReplaceAll(l.text, "_", ""))
	imaginary := strings.HasSuffix(text, "j")
	text = strings.TrimSuffix(text, "j")
	v, ok := integer(strings.TrimSuffix(text, "l"), false)
	if !ok {
		v, ok = real(text)
	}
	if imaginary {
		v = strings.TrimSuffix(v, ".0") + "j"
	}
	return []piece{{text: v}}, ok
}

// pythonString also reads bytes, which the prefix tells apart.
func pythonString(l literal) ([]piece, bool) {
	out, ok, raw, bytes := []piece{{}}, true, false, false
	for _, part := range children(l.node) {
		switch part.Kind() {
		case "string_start":
			raw = strings.ContainsAny(textOf(part, l.source), "rR")
			bytes = strings.ContainsAny(textOf(part, l.source), "bB")
		case "interpolation":
			out = append(out, piece{node: part})
		case "string_content":
			at, end := part.ByteRange()
			for _, e := range children(part) {
				start, after := e.ByteRange()
				text := string(l.source[start:after])
				switch {
				case e.Kind() == "escape_interpolation":
					text = text[:1] // {{ or }}
				case e.Kind() != "escape_sequence" || raw:
					continue
				default:
					var read bool
					text, read = pythonEscape(text, bytes)
					ok = ok && read
				}
				out = append(out, piece{text: string(l.source[at:start])}, piece{text: text})
				at = after
			}
			out = append(out, piece{text: string(l.source[at:end])})
		}
	}
	out = joined(out)
	if bytes {
		out[0].form = "bytes"
	}
	return out, ok
}

// joined leaves out empty text beside holes and joins the rest.
func joined(in []piece) []piece {
	var out []piece
	for _, p := range in {
		if n := len(out); n > 0 && p.node == nil && out[n-1].node == nil {
			out[n-1].text += p.text
		} else {
			out = append(out, p)
		}
	}
	if len(out) == 1 {
		return out
	}
	var kept []piece
	for _, p := range out {
		if p.node != nil || p.text != "" {
			kept = append(kept, p)
		}
	}
	return kept
}

func pythonEscape(text string, bytes bool) (string, bool) {
	c := text[1]
	switch {
	case c == '\n' || c == '\r':
		return "", true
	case c == '\\' || c == '\'' || c == '"':
		return text[1:2], true
	case c == 'x' || !bytes && (c == 'u' || c == 'U'):
		v, err := strconv.ParseUint(text[2:], 16, 32)
		if err != nil || !bytes && !utf8.ValidRune(rune(v)) {
			return text, false
		}
		if bytes {
			return string([]byte{byte(v)}), true
		}
		return string(rune(v)), true
	case c == 'N' && !bytes:
		return text, false // the name of a character
	case c >= '0' && c <= '7':
		v, err := strconv.ParseUint(text[1:], 8, 32)
		if bytes {
			return string([]byte{byte(v)}), err == nil
		}
		return string(rune(v)), err == nil
	}
	if i := strings.IndexByte("abfnrtv", c); i >= 0 {
		return "\a\b\f\n\r\t\v"[i : i+1], true
	}
	return text, true // an unknown escape stays as written
}

// pythonSpec reads the format after the colon of an f-string's hole.
func pythonSpec(l literal) ([]piece, bool) {
	at, end := l.node.ByteRange()
	at++
	out := []piece{{}}
	for _, k := range children(l.node) {
		if !k.IsNamed() {
			continue
		}
		start, after := k.ByteRange()
		out = append(out, piece{text: string(l.source[at:start])}, piece{node: k})
		at = after
	}
	return joined(append(out, piece{text: string(l.source[at:end])})), true
}
