package syntax

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func javaNumber(l literal) ([]piece, bool) { return cNumber(l, false) }

func decimalNumber(l literal) ([]piece, bool) { return cNumber(l, true) }

func kotlinName(l literal) ([]piece, bool) { return one(strings.Trim(l.text, "`"), true) }

func kotlinLabel(l literal) ([]piece, bool) { return one(strings.Trim(l.text, "@`"), true) }

func csharpName(l literal) ([]piece, bool) { return one(strings.TrimPrefix(l.text, "@"), true) }

// csharpFormat reads the N2 of {x:N2}.
func csharpFormat(l literal) ([]piece, bool) { return one(strings.TrimPrefix(l.text, ":"), true) }

func one(s string, ok bool) ([]piece, bool) { return []piece{{text: s}}, ok }

var (
	suffix    = regexp.MustCompile(`(?i)(ul|lu|[ulfdm])$`)
	hexSuffix = regexp.MustCompile(`(?i)(ul|lu|[ul])$`) // f and d are digits
)

// cNumber reads the numbers of these languages. With decimal, a leading zero
// does not make a number octal.
func cNumber(l literal, decimal bool) ([]piece, bool) {
	t := strings.TrimLeft(l.text, "\x00")
	hex := len(t) > 1 && strings.EqualFold(t[:2], "0x")
	if !hex || strings.ContainsAny(t, "pP") {
		t = suffix.ReplaceAllString(t, "")
	} else {
		t = hexSuffix.ReplaceAllString(t, "")
	}
	t = strings.ReplaceAll(t, "_", "")
	if decimal && !hex && len(t) > 1 && t[0] == '0' && (t[1] >= '0' && t[1] <= '9') {
		if t = strings.TrimLeft(t, "0"); t == "" || t[0] < '0' || t[0] > '9' {
			t = "0" + t
		}
	}
	return goNumber(literal{text: t})
}

// unescape reads the escapes of the C family. It is false for one it does not know.
func unescape(s, hashes string, known string) (string, bool) {
	var b strings.Builder
	ok := true
	esc := "\\" + hashes
	for i := 0; i < len(s); {
		if !strings.HasPrefix(s[i:], esc) {
			b.WriteByte(s[i])
			i++
			continue
		}
		i += len(esc)
		if i >= len(s) {
			return b.String(), false
		}
		ch := s[i]
		i++
		hex := func(least, most int) {
			j := i
			for j < len(s) && j < i+most && strings.IndexByte("0123456789abcdefABCDEF", s[j]) >= 0 {
				j++
			}
			v, err := strconv.ParseUint(s[i:j], 16, 32)
			ok = ok && err == nil && j-i >= least
			i = j
			if r := rune(v); utf16.IsSurrogate(r) {
				// Two escapes can make one character. Half of one has no text.
				next, found := strings.CutPrefix(s[i:min(len(s), i+len(esc)+5)], esc+"u")
				low, err := strconv.ParseUint(next, 16, 32)
				if v = uint64(utf16.DecodeRune(r, rune(low))); !found || err != nil || v == utf8.RuneError {
					ok = false
				} else {
					i += len(esc) + 5
				}
			}
			b.WriteRune(rune(v))
		}
		if strings.IndexByte(known, ch) < 0 {
			ok = false
			b.WriteByte(ch)
			continue
		}
		switch ch {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'a':
			b.WriteByte(7)
		case 'v':
			b.WriteByte(11)
		case 'e':
			b.WriteByte(27)
		case 's':
			b.WriteByte(' ')
		case '\n':
		case 'x':
			hex(1, 4)
		case 'U':
			hex(8, 8)
		case 'u':
			for i < len(s) && s[i] == 'u' {
				i++
			}
			if i < len(s) && s[i] == '{' {
				i++
				hex(1, 8)
				i++
			} else {
				hex(4, 4)
			}
		case '0', '1', '2', '3', '4', '5', '6', '7':
			v := int(ch - '0')
			for k := 0; strings.Contains(known, "7") && k < 2 && i < len(s) && s[i] >= '0' && s[i] <= '7' && v*8 < 256; k++ {
				v = v*8 + int(s[i]-'0')
				i++
			}
			b.WriteRune(rune(v))
		default:
			b.WriteByte(ch)
		}
	}
	return b.String(), ok
}

const (
	javaEscapes   = "btnfrs\n\"'\\u01234567"
	kotlinEscapes = "tbrn'\"\\$u"
	swiftEscapes  = "0\\tnr\"'u\n"
	csharpEscapes = "'\"\\0abefnrtvxuU"
)

func javaText(l literal) ([]piece, bool) {
	if t, ok := strings.CutPrefix(l.text, `"""`); ok {
		return one(unescape(javaBlock(strings.TrimSuffix(t, `"""`)), "", javaEscapes))
	}
	return one(unescape(l.text[1:max(1, len(l.text)-1)], "", javaEscapes))
}

// javaBlock strips the shared indentation. The line of the closing quotes counts.
func javaBlock(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	_, s, _ = strings.Cut(s, "\n")
	lines := strings.Split(s, "\n")
	indent := -1
	for i, l := range lines {
		if w := len(l) - len(strings.TrimLeft(l, " \t")); (w < len(l) || i == len(lines)-1) && (indent < 0 || w < indent) {
			indent = w
		}
	}
	for i, l := range lines {
		lines[i] = strings.TrimRight(l[min(indent, len(l)):], " \t")
	}
	return strings.Join(lines, "\n")
}

// closing strips the first line end, and the indentation that stands before the
// closing quotes from each line, as Swift and C# do. The part is one stretch of
// the text; first and last say whether it touches the quotes.
func closing(s, indent string, first, last bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if first {
		_, s, _ = strings.Cut(s, "\n")
		s = strings.TrimPrefix(s, indent)
	}
	s = strings.ReplaceAll(s, "\n"+indent, "\n")
	if last {
		if i := strings.LastIndexByte(s, '\n'); i >= 0 && strings.TrimSpace(s[i:]) == "" {
			s = s[:i]
		} else if strings.TrimSpace(s) == "" {
			s = ""
		}
	}
	return s
}

func indentOf(text, quotes string) string {
	text = strings.TrimSuffix(text, quotes)
	i := strings.LastIndexByte(text, '\n')
	return text[i+1:]
}

var dollar = regexp.MustCompile("\\$([\\p{L}_][\\p{L}\\p{Nd}_]*|`[^`]+`)")

// kotlinHoles splits out the names that the grammar leaves in plain text.
func kotlinHoles(s string, raw bool) ([]piece, bool) {
	var out []piece
	ok := true
	text := func(t string) {
		if t == "" {
			return
		}
		if !raw {
			var good bool
			t, good = unescape(t, "", kotlinEscapes)
			ok = ok && good
		}
		out = append(out, piece{text: t})
	}
	for from := 0; ; {
		w := dollar.FindStringSubmatchIndex(s[from:])
		if w == nil {
			text(s)
			return out, ok
		}
		start := from + w[0]
		slashes := 0
		for !raw && start-slashes > 0 && s[start-slashes-1] == '\\' {
			slashes++
		}
		if slashes%2 == 1 {
			from = start + 1
			continue
		}
		text(s[:start])
		out = append(out, piece{text: strings.Trim(s[from+w[2]:from+w[3]], "`"), hole: true})
		s, from = s[from+w[1]:], 0
	}
}

func kotlinText(l literal) ([]piece, bool) {
	if t, ok := strings.CutPrefix(l.text, `"""`); ok {
		return whole(kotlinHoles(strings.TrimSuffix(t, `"""`), true))
	}
	inside := l.text[1:max(1, len(l.text)-1)]
	if strings.HasPrefix(l.text, "'") {
		return one(unescape(inside, "", kotlinEscapes))
	}
	return whole(kotlinHoles(inside, false))
}

// whole gives an empty string its one empty piece.
func whole(p []piece, ok bool) ([]piece, bool) {
	if len(p) == 0 {
		return one("", ok)
	}
	return p, ok
}

func parentText(l literal) string { return l.node.Parent().Utf8Text(l.source) }

// kotlinPart reads one stretch of a string that has other parts. The grammar
// makes a $ a stretch of its own and leaves the name of the hole to the next.
func kotlinPart(l literal) ([]piece, bool) {
	raw := strings.HasPrefix(parentText(l), `"""`)
	stretch := func(n *ts.Node) string {
		if n == nil || n.Kind() != "string_content" {
			return ""
		}
		return n.Utf8Text(l.source)
	}
	next, prev := stretch(l.node.NextSibling()), stretch(l.node.PrevSibling())
	switch {
	case l.text == "$" && next != "" && next != "$":
		return nil, true
	case l.text != "$" && prev == "$":
		return kotlinHoles("$"+l.text, raw)
	}
	return kotlinHoles(l.text, raw)
}

func edges(n *ts.Node) (first, last bool) {
	p := n.Parent()
	var named []uintptr
	for i := range p.NamedChildCount() {
		named = append(named, p.NamedChild(i).Id())
	}
	return len(named) > 0 && named[0] == n.Id(), len(named) > 0 && named[len(named)-1] == n.Id()
}

func hashesOf(s string) string { return s[:len(s)-len(strings.TrimLeft(s, "#"))] }

func swiftText(l literal) ([]piece, bool) {
	h := hashesOf(l.text)
	t := strings.TrimSuffix(l.text[len(h):], h)
	if b, ok := strings.CutPrefix(t, `"""`); ok && len(t) >= 6 {
		return one(unescape(closing(strings.TrimSuffix(b, `"""`), indentOf(t, `"""`), true, true), h, swiftEscapes))
	}
	return one(unescape(t[1:max(1, len(t)-1)], h, swiftEscapes))
}

func swiftPart(l literal) ([]piece, bool) {
	whole := parentText(l)
	h := hashesOf(whole)
	t := l.text
	if strings.HasPrefix(whole[len(h):], `"""`) {
		first, last := edges(l.node)
		if !strings.HasPrefix(t, "\\") {
			t = closing(t, indentOf(whole, `"""`+h), first, last)
		}
	}
	return one(unescape(t, h, swiftEscapes))
}

func csharpText(l literal) ([]piece, bool) {
	t := strings.TrimSuffix(strings.TrimSuffix(l.text, "u8"), "U8")
	if v, ok := strings.CutPrefix(t, `@"`); ok {
		return one(strings.ReplaceAll(strings.TrimSuffix(v, `"`), `""`, `"`), true)
	}
	q := t[:len(t)-len(strings.TrimLeft(t, `"`))]
	if len(q) >= 3 && len(q) < len(t) {
		b := strings.TrimSuffix(t[len(q):], q)
		if strings.Contains(b, "\n") {
			b = closing(b, indentOf(t, q), true, true)
		}
		return one(b, true)
	}
	return one(unescape(t[1:max(1, len(t)-1)], "", csharpEscapes))
}

var start = regexp.MustCompile(`^([$@]*)("+)`)

func csharpPart(l literal) ([]piece, bool) {
	whole := parentText(l)
	m := start.FindStringSubmatch(whole)
	if m == nil {
		return nil, false
	}
	if len(m[2]) >= 3 {
		if !strings.Contains(whole, "\n") {
			return one(l.text, true)
		}
		first, last := int(l.node.StartByte()) == int(l.node.Parent().StartByte())+len(m[0]), int(l.node.EndByte()) == int(l.node.Parent().EndByte())-len(m[2])
		return one(closing(l.text, indentOf(whole, m[2]), first, last), true)
	}
	t := strings.ReplaceAll(strings.ReplaceAll(l.text, "{{", "{"), "}}", "}")
	if strings.Contains(m[1], "@") {
		return one(strings.ReplaceAll(t, `""`, `"`), true)
	}
	return one(unescape(t, "", csharpEscapes))
}
