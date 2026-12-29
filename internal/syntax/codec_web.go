package syntax

import (
	"html"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

func jsRegex(l literal) ([]piece, bool) { return []piece{{text: l.text}}, true }

func jsxString(l literal) ([]piece, bool) {
	if len(l.text) < 2 {
		return nil, false
	}
	return []piece{{text: html.UnescapeString(l.text[1 : len(l.text)-1])}}, true
}

func jsxCharacter(l literal) ([]piece, bool) {
	return []piece{{text: html.UnescapeString(l.text)}}, true
}

var jsEscape = regexp.MustCompile(`\\(u\{[0-9a-fA-F]+\}|u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|[0-3][0-7]{0,2}|[4-7][0-7]?|\r\n|(?s:.))`)

// jsText decodes text without its quotes. Half of a surrogate pair cannot be
// written as UTF-8, so such text is not complete.
func jsText(l literal) ([]piece, bool) {
	ok := true
	var out strings.Builder
	var high rune
	put := func(r rune) {
		switch {
		case high != 0 && utf16.DecodeRune(high, r) != '\uFFFD':
			out.WriteRune(utf16.DecodeRune(high, r))
			high = 0
			return
		case high != 0:
			ok, high = false, 0
		}
		if utf16.IsSurrogate(r) {
			if r < 0xDC00 {
				high = r
			} else {
				ok = false
			}
			return
		}
		out.WriteRune(r)
	}
	rest := strings.ReplaceAll(strings.ReplaceAll(l.text, "\r\n", "\n"), "\r", "\n")
	for rest != "" {
		at := jsEscape.FindStringIndex(rest)
		if at == nil {
			at = []int{len(rest), len(rest)}
		}
		for _, r := range rest[:at[0]] {
			put(r)
		}
		if at[0] == at[1] {
			break
		}
		e := rest[at[0]+1 : at[1]]
		rest = rest[at[1]:]
		switch {
		case len(e) > 1 && (e[0] == 'u' || e[0] == 'x'):
			v, err := strconv.ParseInt(strings.Trim(e[1:], "{}"), 16, 32)
			ok = ok && err == nil
			put(rune(v))
		case e[0] >= '0' && e[0] <= '7':
			v, _ := strconv.ParseInt(e, 8, 32)
			put(rune(v))
		case e == "\n" || e == "\r" || e == "\u2028" || e == "\u2029":
		case strings.Contains("ntrbfv", e):
			put(rune("\n\t\r\b\f\v"[strings.Index("ntrbfv", e)]))
		default:
			for _, r := range e {
				put(r)
			}
		}
	}
	return []piece{{text: out.String()}}, ok && high == 0
}

func jsString(l literal) ([]piece, bool) {
	if len(l.text) < 2 {
		return nil, false
	}
	l.text = l.text[1 : len(l.text)-1]
	return jsText(l)
}

// jsName reads the name of a member, which may be written as a string.
func jsName(l literal) ([]piece, bool) {
	if strings.HasPrefix(l.text, "'") || strings.HasPrefix(l.text, `"`) {
		return jsString(l)
	}
	return []piece{{text: l.text}}, true
}

var oldOctal = regexp.MustCompile(`^0[0-7]+$`)

const bigintType = "bigint"

// UnaryPlus reports whether the sign preserves a numeric literal or
// necessarily raises an exception. Other conversions remain open.
func (l LiteralValue) UnaryPlus() (preserves bool, failure string) {
	if !l.Complete || l.Form != "number" {
		return false, ""
	}
	if l.Type == bigintType {
		return false, "globalThis.TypeError"
	}
	return l.Type == "", ""
}

// jsNumber gives the value that the program has. A number is a double, so
// 9007199254740993 is 9007199254740992, and there is one kind of it. A bigint is
// exact, and 1n is not 1.
func jsNumber(l literal) ([]piece, bool) {
	s, whole := strings.CutSuffix(strings.ReplaceAll(l.text, "_", ""), "n")
	if oldOctal.MatchString(s) {
		s = "0o" + s[1:]
	}
	if len(s) > 1 && s[0] == '0' && s[1] >= '0' && s[1] <= '9' {
		s = strings.TrimLeft(s[:len(s)-1], "0") + s[len(s)-1:]
	}
	i, ok := new(big.Int).SetString(s, 0)
	switch {
	case whole && ok:
		return []piece{{text: i.String(), number: "integer", typ: bigintType}}, true
	case whole:
		return nil, false
	case ok:
		s = i.String()
	}
	v, ok := double(s)
	return []piece{{text: v}}, ok
}

// jsxText drops the line breaks and indentation around text, as the JSX
// transform does. Blank lines alone are nothing.
func jsxText(l literal) ([]piece, bool) {
	lines := strings.Split(strings.ReplaceAll(l.text, "\r", ""), "\n")
	var out []string
	for i, line := range lines {
		if i > 0 {
			line = strings.TrimLeft(line, " \t")
		}
		if i < len(lines)-1 {
			line = strings.TrimRight(line, " \t")
		}
		if line != "" {
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return nil, true
	}
	return []piece{{text: html.UnescapeString(strings.Join(out, " "))}}, true
}
