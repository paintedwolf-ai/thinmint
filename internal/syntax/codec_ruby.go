package syntax

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// rubyNumber reads a rational such as 1.5r as an exact decimal, and an imaginary
// number as its factor. The grammar puts the suffixes around the number.
func rubyNumber(l literal) ([]piece, bool) {
	text := strings.ToLower(strings.ReplaceAll(l.text, "_", ""))
	// No base has the digits i and r, so what ends in them is a suffix.
	text, imaginary := strings.CutSuffix(text, "i")
	text, rational := strings.CutSuffix(text, "r")
	v, ok := integer(text, true)
	p := piece{text: v, number: "integer"}
	switch {
	case !ok && rational:
		// 1.5r is exact, so it does not go through a double.
		whole, part, _ := strings.Cut(text, ".")
		_, ok = integer(whole+part, false)
		p.text = strings.TrimSuffix(strings.TrimRight(whole+"."+part, "0"), ".")
	case !ok:
		p.number = "real"
		p.text, ok = double(text)
	}
	if rational {
		p.number, p.typ = "decimal", "::Rational"
	}
	if imaginary {
		p.number, p.typ = "imaginary", ""
	}
	return []piece{p}, ok
}

func rubyCharacter(l literal) ([]piece, bool) {
	text := l.text[1:]
	if text[0] != '\\' {
		return []piece{{text: text}}, true
	}
	text, ok := rubyEscape(text)
	return []piece{{text: text}}, ok
}

var (
	rubyRaw       = regexp.MustCompile(`^(:?'|%[qwis])`)
	rubyRawEscape = regexp.MustCompile(`\\([\\'])`)
)

// rubyString also reads symbols. The first token says whether escapes work, and
// for a word of %w() it belongs to the list.
func rubyString(l literal) ([]piece, bool) {
	if l.node.Kind() == "simple_symbol" {
		return []piece{{text: l.text[1:]}}, true
	}
	open := l.node
	if strings.HasPrefix(open.Kind(), "bare_") {
		open = open.Parent()
	}
	raw := rubyRaw.MatchString(textOf(open.Child(0), l.source))
	return rubyPieces(l.node, l.source, raw, func(_ *ts.Node, s string) string { return s })
}

// rubyRegex keeps escapes, which belong to the pattern, and puts its options in front.
func rubyRegex(l literal) ([]piece, bool) {
	kids := children(l.node)
	start, end := textOf(kids[0], l.source), textOf(kids[len(kids)-1], l.source)
	text := l.text[len(start) : len(l.text)-len(end)]
	if options := end[1:]; options != "" {
		text = "(?" + options + ")" + text
	}
	return []piece{{text: text}}, true
}

func rubyPieces(n *ts.Node, source []byte, raw bool, edit func(*ts.Node, string) string) ([]piece, bool) {
	out, ok := []piece{{}}, true
	for _, k := range children(n) {
		text := textOf(k, source)
		switch k.Kind() {
		case "interpolation":
			out = append(out, piece{node: k})
			continue
		case "string_content", "heredoc_content":
			text = edit(k, text)
			if raw && k.Kind() == "string_content" {
				text = rubyRawEscape.ReplaceAllString(text, "$1")
			}
		case "escape_sequence":
			if raw {
				text = rubyRawEscape.ReplaceAllString(text, "$1")
				break
			}
			var read bool
			text, read = rubyEscape(text)
			ok = ok && read
		default:
			continue
		}
		out = append(out, piece{text: text})
	}
	return joined(out), ok
}

func rubyEscape(text string) (string, bool) {
	c := text[1]
	switch {
	case c == '\n':
		return "", true
	case c == 'u':
		var out strings.Builder
		for _, h := range strings.Fields(strings.Trim(text[2:], "{}")) {
			v, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				return text, false
			}
			out.WriteRune(rune(v))
		}
		return out.String(), true
	case c == 'x':
		v, err := strconv.ParseUint(text[2:], 16, 8)
		return string([]byte{byte(v)}), err == nil
	case c >= '0' && c <= '7':
		v, err := strconv.ParseUint(text[1:], 8, 16)
		return string([]byte{byte(v)}), err == nil
	case c == 'c' || c == 'C' || c == 'M':
		return text, false // a control or meta character
	}
	if i := strings.IndexByte("abefnrstv", c); i >= 0 {
		return "\a\b\x1b\f\n\r \t\v"[i : i+1], true
	}
	return text[1:], true
}

// rubyHeredoc reads the body that belongs to a start. Bodies stand after the
// line, in the order of the starts.
func rubyHeredoc(l literal) ([]piece, bool) {
	body := heredocBody(l.node)
	if body == nil {
		return nil, false
	}
	indent := 0
	if strings.HasPrefix(l.text, "<<~") {
		indent = 1000
		lines := strings.Split(textOf(body, l.source), "\n")
		for _, line := range lines[:len(lines)-1] {
			if text := strings.TrimLeft(line, " \t"); text != "" {
				indent = min(indent, len(line)-len(text))
			}
		}
	}
	strip := regexp.MustCompile(`(?m)^[ \t]{0,` + strconv.Itoa(indent) + `}`)
	out, ok := rubyPieces(body, l.source, strings.Contains(l.text, "'"), func(k *ts.Node, text string) string {
		// Text behind a hole or an escape starts within a line, whose indent stays.
		start, _ := k.ByteRange()
		line := 0
		if start > 0 && l.source[start-1] != '\n' {
			if line = strings.IndexByte(text, '\n') + 1; line == 0 {
				return text
			}
		}
		return text[:line] + strip.ReplaceAllString(text[line:], "")
	})
	if len(out) == 0 {
		return []piece{{}}, ok
	}
	// The line end after the start and the indent of the end word are not text.
	if start, _ := body.ByteRange(); out[0].node == nil && l.source[start] == '\n' {
		out[0].text = strings.TrimPrefix(out[0].text, "\n")
	}
	if last := &out[len(out)-1]; last.node == nil {
		line := strings.LastIndexByte(last.text, '\n') + 1
		if strings.Trim(last.text[line:], " \t") == "" {
			last.text = last.text[:line]
		}
	}
	return joined(out), ok
}

func heredocBody(start *ts.Node) *ts.Node {
	root := start
	for p := root.Parent(); p != nil; p = p.Parent() {
		root = p
	}
	var found []*ts.Node
	var walk func(n *ts.Node)
	walk = func(n *ts.Node) {
		if n.Kind() == "heredoc_beginning" || n.Kind() == "heredoc_body" {
			found = append(found, n)
		}
		for _, k := range children(n) {
			walk(k)
		}
	}
	walk(root)
	slices.SortStableFunc(found, func(a, b *ts.Node) int { return int(a.StartByte()) - int(b.StartByte()) })
	var open []uintptr
	for _, n := range found {
		if n.Kind() == "heredoc_beginning" {
			open = append(open, n.Id())
			continue
		}
		if len(open) == 0 {
			return nil
		}
		if open[0] == start.Id() {
			return n
		}
		open = open[1:]
	}
	return nil
}
