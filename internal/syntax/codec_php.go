package syntax

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	phpNames = namesOf("php")

	phpInteger, phpQuoted, phpShell = phpNames.kind("integer"), phpNames.kind("string"), phpNames.kind("shell_command_expression")
	phpContent, phpEscaped          = phpNames.kind("string_content"), phpNames.kind("escape_sequence")
	phpNowdoc, phpNowdocText        = phpNames.kind("nowdoc"), phpNames.kind("nowdoc_string")
	phpComment                      = phpNames.kind("comment")
	phpValue, phpEnd                = phpNames.field("value"), phpNames.field("end_tag")
)

var maxInt = new(big.Int).SetUint64(1<<63 - 1)

// phpNumber gives a float for an integer that does not fit.
func phpNumber(l literal) ([]piece, bool) {
	text := strings.ToLower(strings.ReplaceAll(l.text, "_", ""))
	if l.node == nil || l.node.is(phpInteger) {
		v, ok := integer(text, true)
		if n, _ := new(big.Int).SetString(v, 10); n != nil && n.Cmp(maxInt) > 0 {
			text = v
		} else if ok {
			return []piece{{text: v, number: "integer"}}, true
		}
	}
	v, ok := double(text)
	return []piece{{text: v, number: "real"}}, ok
}

func phpString(l literal) ([]piece, bool) {
	quote := `"`
	if l.node.is(phpQuoted) {
		quote = "'"
	} else if l.node.is(phpShell) {
		quote = "`"
	}
	return phpPieces(l.node, l.source, quote, nil)
}

// phpPieces reads the text between the holes from the source, since the grammar
// marks escapes that the quotes do not have. With gap, the text between the
// nodes counts too, and gap reads all of it.
func phpPieces(n *node, source []byte, quote string, gap func(from, to uint) string) ([]piece, bool) {
	out, ok := []piece{{}}, true
	raw, at := "", n.StartByte()
	flush := func() {
		text, read := phpText(raw, quote)
		out, ok, raw = append(out, piece{text: text}), ok && read, ""
	}
	for _, k := range children(n) {
		if gap != nil {
			raw += gap(at, k.StartByte())
			at = k.EndByte()
		}
		switch {
		case k.is(phpContent, phpEscaped, phpNowdocText):
			if gap != nil {
				raw += gap(k.StartByte(), k.EndByte())
			} else {
				raw += textOf(k, source)
			}
		case k.IsNamed():
			flush()
			out = append(out, piece{node: k})
		}
	}
	if gap != nil {
		raw += gap(at, uint(len(source)))
	}
	flush()
	return joined(out), ok
}

var phpEscape = regexp.MustCompile(`\\(?:u\{[^}]*\}|[xX][0-9A-Fa-f]{1,2}|[0-7]{1,3}|(?s:.))`)

// phpText reads the escapes of a text. The quote is empty for a heredoc and < for
// a nowdoc, which has none. An unknown escape stays as it is written.
func phpText(text, quote string) (string, bool) {
	ok := true
	return phpEscape.ReplaceAllStringFunc(text, func(m string) string {
		c := m[1]
		switch {
		case quote == "<":
			return m
		case quote == "'":
			if c == '\\' || c == '\'' {
				return m[1:]
			}
		case c == '\\' || c == '$' || m[1:] == quote:
			return m[1:]
		case strings.IndexByte("efnrtv", c) >= 0:
			i := strings.IndexByte("efnrtv", c)
			return "\x1b\f\n\r\t\v"[i : i+1]
		case c == 'u' && len(m) > 2:
			v, err := strconv.ParseUint(m[3:len(m)-1], 16, 32)
			ok = ok && err == nil && utf8.ValidRune(rune(v))
			return string(rune(v))
		case (c == 'x' || c == 'X') && len(m) > 2:
			v, _ := strconv.ParseUint(m[2:], 16, 8)
			return string([]byte{byte(v)})
		case c >= '0' && c <= '7':
			v, _ := strconv.ParseUint(m[1:], 8, 16)
			return string([]byte{byte(v)})
		}
		return m
	}), ok
}

// phpHeredoc takes the indent of the end word from every line. The line ends
// after the start and before the end word are not text. The grammar has no node
// for the space around a line end, so the text also comes from between the nodes.
func phpHeredoc(l literal) ([]piece, bool) {
	body, end := l.node.ChildByFieldName(phpValue), l.node.ChildByFieldName(phpEnd)
	if body == nil || end == nil {
		return []piece{{}}, end != nil
	}
	first := int(l.node.StartByte()) + strings.IndexByte(l.text, '\n') + 1
	endLine := strings.LastIndexByte(string(l.source[:end.StartByte()]), '\n') + 1
	last := endLine - 1
	if last > first && l.source[last-1] == '\r' {
		last--
	}
	line := string(l.source[endLine:end.EndByte()])
	indent := len(line) - len(strings.TrimLeft(line, " \t"))
	strip := regexp.MustCompile(`(?m)^[ \t]{0,` + strconv.Itoa(indent) + `}`)
	quote := ""
	if l.node.is(phpNowdoc) {
		quote = "<"
	}
	return phpPieces(body, l.source, quote, func(a, b uint) string {
		from, to := max(int(a), first), min(int(b), last)
		if from >= to {
			return ""
		}
		text := string(l.source[from:to])
		// Text behind a hole or an escape starts within a line.
		line := 0
		if l.source[from-1] != '\n' {
			if line = strings.IndexByte(text, '\n') + 1; line == 0 {
				return text
			}
		}
		return text[:line] + strip.ReplaceAllString(text[line:], "")
	})
}
