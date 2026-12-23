package syntax

import (
	"math"
	"strconv"
	"strings"
)

// csharpNumber gives 1u and 1L the wider type of the language if the value needs it.
func csharpNumber(l literal) ([]piece, bool) {
	text := strings.ToLower(strings.ReplaceAll(l.text, "_", ""))
	if t, ok := strings.CutSuffix(text, "m"); ok {
		if !strings.ContainsAny(t, ".e") {
			t += ".0" // or a leading zero is a base
		}
		p, ok := goNumber(literal{text: t})
		p[0].number, p[0].typ = "decimal", "System.Decimal"
		return p, ok
	}
	if t, ok := strings.CutSuffix(text, "lu"); ok {
		text = t + "ul"
	}
	p, ok := cNumber(text, false, map[string]string{"l": "System.Int64", "u": "System.UInt32", "ul": "System.UInt64", "f": "System.Single", "d": "System.Double"})
	v, err := strconv.ParseUint(p[0].text, 10, 64)
	if err == nil && (p[0].typ == "System.UInt32" && v > math.MaxUint32 || p[0].typ == "System.Int64" && v > math.MaxInt64) {
		p[0].typ = "System.UInt64"
	}
	return p, ok
}

func csharpCharacter(l literal) ([]piece, bool) { return character(l, csharpEscapes) }

func swiftNumber(l literal) ([]piece, bool) { return cNumber(l.text, false, nil) }

func swiftName(l literal) ([]piece, bool) { return one(strings.Trim(l.text, "`"), true) }

func swiftLabel(l literal) ([]piece, bool) { return one(strings.TrimSuffix(l.text, ":"), true) }

// swiftRegex takes the slashes off, and the # around them.
func swiftRegex(l literal) ([]piece, bool) {
	h := hashesOf(l.text)
	t := strings.TrimSuffix(l.text[len(h):], h)
	return one(unquoted(t), len(t) > 1)
}

// swiftRawPart takes off the quotes, which the grammar gives to the first and the
// last part of a raw text.
func swiftRawPart(l literal) ([]piece, bool) {
	t := strings.TrimPrefix(strings.TrimLeft(l.text, "#"), `"`)
	if t != l.text && strings.HasPrefix(t, `""`) {
		return one("", false) // several lines, whose indentation the last one gives
	}
	if end := strings.TrimRight(t, "#"); end != t {
		t = strings.TrimSuffix(end, `"`)
	}
	return one(t, true)
}
