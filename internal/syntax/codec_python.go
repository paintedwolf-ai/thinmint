package syntax

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	pythonNames = namesIn("python")

	pythonStart, pythonContent             = pythonNames.kind("string_start"), pythonNames.kind("string_content")
	pythonHole, pythonBrace, pythonEscaped = pythonNames.kind("interpolation"), pythonNames.kind("escape_interpolation"), pythonNames.kind("escape_sequence")
)

func children(n *node) []*node {
	var out []*node
	for i := range n.ChildCount() {
		out = append(out, n.Child(i))
	}
	return out
}

func textOf(n *node, source []byte) string {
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

// pythonNumber reads 1e1000 as infinity, as Python does.
func pythonNumber(l literal) ([]piece, bool) {
	text := strings.ToLower(strings.ReplaceAll(l.text, "_", ""))
	text, imaginary := strings.CutSuffix(text, "j")
	number := "integer"
	v, ok := integer(text, false)
	if !ok || imaginary {
		number = "real"
		v, ok = double(text)
		if f, _ := strconv.ParseFloat(text, 64); math.IsInf(f, 1) {
			v, ok = "inf", true
		}
	}
	if imaginary {
		number = "imaginary"
	}
	return []piece{{text: v, number: number}}, ok
}

// pythonString also reads bytes, which the prefix tells apart.
func pythonString(l literal) ([]piece, bool) {
	out, ok, raw, bytes := []piece{{}}, true, false, false
	for _, part := range children(l.node) {
		switch {
		case part.is(pythonStart):
			raw = strings.ContainsAny(textOf(part, l.source), "rR")
			bytes = strings.ContainsAny(textOf(part, l.source), "bB")
		case part.is(pythonHole):
			out = append(out, piece{node: part})
		case part.is(pythonContent):
			at, end := part.ByteRange()
			for _, e := range children(part) {
				start, after := e.ByteRange()
				text := string(l.source[start:after])
				switch {
				case e.is(pythonBrace):
					text = text[:1] // {{ or }}
				case !e.is(pythonEscaped):
					ok = ok && !e.IsNamed()
					continue
				case raw:
					continue
				default:
					var read bool
					text, read = pythonEscape(text, bytes)
					ok = ok && read
				}
				out = append(out, piece{text: normalizePythonNewlines(string(l.source[at:start]))}, piece{text: text})
				at = after
			}
			out = append(out, piece{text: normalizePythonNewlines(string(l.source[at:end]))})
		}
	}
	out = joined(out)
	if bytes {
		out[0].form = "bytes"
	}
	return out, ok
}

// normalizePythonNewlines translates physical CRLF and CR line endings in
// un-escaped Python source text to LF without altering decoded escape sequences.
func normalizePythonNewlines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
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
	raw := pythonSpecRaw(l.node, l.source)
	out, ok := []piece{{}}, true
	for _, k := range children(l.node) {
		if !k.IsNamed() {
			continue
		}
		start, after := k.ByteRange()
		seg := string(l.source[at:start])
		if raw {
			out = append(out, piece{text: normalizePythonNewlines(seg)}, piece{node: k})
		} else {
			dec, segOK, splitNamed := decodePythonSpecText(seg)
			ok = ok && segOK
			out = append(out, piece{text: dec})
			if !splitNamed {
				out = append(out, piece{node: k})
			} else {
				k.read = true
			}
		}
		at = after
	}
	tail := string(l.source[at:end])
	if raw {
		return joined(append(out, piece{text: normalizePythonNewlines(tail)})), ok
	}
	dec, tailOK, _ := decodePythonSpecText(tail)
	return joined(append(out, piece{text: dec})), ok && tailOK
}

func pythonSpecRaw(n *node, source []byte) bool {
	for p := n.parent; p != nil; p = p.parent {
		if p.symbol.kind != "string" {
			continue
		}
		for _, ch := range children(p) {
			if ch.is(pythonStart) {
				return strings.ContainsAny(textOf(ch, source), "rR")
			}
		}
		return false
	}
	return false
}

// decodePythonSpecText decodes nonraw Python format-spec text using pythonEscape,
// normalizing physical CRLF/CR only on un-escaped runs. splitNamed reports when
// the slice ends with an unescaped \N that Tree-sitter split from its {NAME}.
func decodePythonSpecText(s string) (string, bool, bool) {
	var b strings.Builder
	ok, plain := true, 0
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			i++
			continue
		}
		b.WriteString(normalizePythonNewlines(s[plain:i]))
		if i+1 >= len(s) {
			return b.String() + "\\", false, false
		}
		c := s[i+1]
		switch {
		case c == '\r' && i+2 < len(s) && s[i+2] == '\n':
			i += 3
		case c == '\n' || c == '\r':
			i += 2
		case c == 'N':
			if i+2 == len(s) {
				return b.String() + `\N`, false, true
			}
			b.WriteString(`\N`)
			ok = false
			i += 2
		case c == 'x' || c == 'u' || c == 'U':
			w := 4
			if c == 'u' {
				w = 6
			} else if c == 'U' {
				w = 10
			}
			if i+w > len(s) {
				return b.String() + s[i:], false, false
			}
			dec, read := pythonEscape(s[i:i+w], false)
			b.WriteString(dec)
			ok = ok && read
			i += w
		case c >= '0' && c <= '7':
			end := i + 2
			for end < len(s) && end < i+4 && s[end] >= '0' && s[end] <= '7' {
				end++
			}
			dec, read := pythonEscape(s[i:end], false)
			b.WriteString(dec)
			ok = ok && read
			i = end
		default:
			_, size := utf8.DecodeRuneInString(s[i+1:])
			if size > 1 {
				b.WriteString(s[i : i+1+size])
				i += 1 + size
			} else {
				dec, read := pythonEscape(s[i:i+2], false)
				b.WriteString(dec)
				ok = ok && read
				i += 2
			}
		}
		plain = i
	}
	b.WriteString(normalizePythonNewlines(s[plain:]))
	return b.String(), ok, false
}
