package syntax

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Setting is a section heading (including its brackets) or a key and
// its value, including any continuation lines. For TOML settings, Path
// carries the exact parsed key/heading segments without collapsing dots.
type Setting struct {
	Heading, Key, Value string
	Path                []string
}

var (
	heading        = regexp.MustCompile(`^(\[+[^\[\]]+\]+)\s*(?:[#;].*)?$`)
	tomlAssignment = regexp.MustCompile(`^(?:[^="'#]|"(?:[^"\\]|\\.)*"|'[^']*')+=`)
)

// ReadSettings visits the supported INI or TOML settings in source order.
// It returns false on a line whose meaning is not known.
func ReadSettings(data []byte, toml bool, visit func(Setting)) bool {
	if !utf8.Valid(data) {
		return false
	}
	contents := strings.TrimPrefix(string(data), "\ufeff")
	lines := strings.Split(contents, "\n")
	for i := 0; i < len(lines); i++ {
		text := strings.TrimSpace(lines[i])
		if text == "" || text[0] == '#' || text[0] == ';' && !toml {
			continue
		}
		if toml && text[0] == '[' {
			h, segs, ok := parseTOMLHeading(text)
			if !ok {
				return false
			}
			visit(Setting{Heading: h, Path: segs})
			continue
		}
		if !toml {
			if m := heading.FindStringSubmatch(text); m != nil {
				visit(Setting{Heading: m[1]})
				continue
			}
		}
		at := strings.IndexByte(text, '=')
		if toml {
			// A quoted key may contain '=', and values may have more.
			at = len(tomlAssignment.FindString(text)) - 1
		} else if colon := strings.IndexByte(text, ':'); colon >= 0 && (at < 0 || colon < at) {
			at = colon
		}
		if at <= 0 {
			return false
		}
		rawKey := strings.TrimSpace(text[:at])
		var segs []string
		if toml {
			var ok bool
			segs, ok = parseTOMLKey(rawKey)
			if !ok {
				return false
			}
		}
		value := strings.TrimSpace(text[at+1:])
		n, ok := continuations(value, lines[i+1:], toml)
		if !ok {
			return false
		}
		if n > 0 {
			lines[i] = value
			for j := i + 1; j <= i+n; j++ {
				lines[j] = strings.TrimSpace(lines[j])
			}
			value = strings.Join(lines[i:i+n+1], "\n")
			i += n
		}
		visit(Setting{Key: rawKey, Value: value, Path: segs})
	}
	return true
}

// Count continuation lines before joining them, so a large value is read
// once. TOML permits long strings and lists. INI continues by indentation.
func continuations(value string, lines []string, toml bool) (int, bool) {
	if !toml {
		for i, line := range lines {
			if strings.TrimSpace(line) == "" || line[0] != ' ' && line[0] != '\t' {
				return i, true
			}
		}
		return len(lines), true
	}
	if strings.HasPrefix(value, "{") {
		q, depth, ok := scanTOMLLine(value, tomlQuoteNone, tomlDepth{})
		if !ok || q != tomlQuoteNone || depth.bracket != 0 || depth.brace != 0 {
			return 0, false
		}
		return 0, true
	}
	if !strings.HasPrefix(value, "[") && !strings.HasPrefix(value, `"`) && !strings.HasPrefix(value, `'`) {
		return 0, true
	}
	q, depth, ok := scanTOMLLine(value, tomlQuoteNone, tomlDepth{})
	if !ok {
		return 0, false
	}
	n := 0
	for q != tomlQuoteNone || depth.bracket > 0 || depth.brace > 0 {
		if n >= len(lines) {
			return 0, false
		}
		q, depth, ok = scanTOMLLine(lines[n], q, depth)
		if !ok {
			return 0, false
		}
		n++
	}
	return n, true
}

func parseTOMLHeading(text string) (string, []string, bool) {
	double := strings.HasPrefix(text, "[[")
	openLen := 1
	if double {
		openLen = 2
	}
	// Find matching close bracket(s) outside quoted segments.
	var q tomlQuote
	closeAt := -1
	for i := openLen; i < len(text); {
		switch q {
		case tomlQuoteNone:
			switch text[i] {
			case '"':
				q = tomlQuoteBasic
				i++
			case '\'':
				q = tomlQuoteLiteral
				i++
			case ']':
				if double {
					if i+1 >= len(text) || text[i+1] != ']' {
						return "", nil, false
					}
					closeAt = i
				} else {
					closeAt = i
				}
			default:
				i++
			}
		case tomlQuoteBasic:
			if text[i] == '\\' {
				if i+1 >= len(text) {
					return "", nil, false
				}
				i += 2
				continue
			}
			if text[i] == '"' {
				q = tomlQuoteNone
			}
			i++
		case tomlQuoteLiteral:
			if text[i] == '\'' {
				q = tomlQuoteNone
			}
			i++
		}
		if closeAt >= 0 {
			break
		}
	}
	if closeAt < 0 || q != tomlQuoteNone {
		return "", nil, false
	}
	rest := strings.TrimSpace(text[closeAt+openLen:])
	if rest != "" && rest[0] != '#' {
		return "", nil, false
	}
	segs, ok := parseTOMLKey(strings.TrimSpace(text[openLen:closeAt]))
	if !ok {
		return "", nil, false
	}
	return text[:closeAt+openLen], segs, true
}

func parseTOMLKey(raw string) ([]string, bool) {
	if raw == "" {
		return nil, false
	}
	var segs []string
	for i := 0; i < len(raw); {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= len(raw) {
			return nil, false
		}
		var seg string
		switch raw[i] {
		case '"':
			var b strings.Builder
			i++
			closed := false
			for i < len(raw) {
				if raw[i] == '"' {
					i++
					closed = true
					break
				}
				if raw[i] == '\\' {
					if i+1 >= len(raw) {
						return nil, false
					}
					r, adv, ok := unescapeTOMLBasic(raw[i+1:])
					if !ok {
						return nil, false
					}
					b.WriteRune(r)
					i += 1 + adv
					continue
				}
				b.WriteByte(raw[i])
				i++
			}
			if !closed {
				return nil, false
			}
			seg = b.String()
		case '\'':
			start := i + 1
			end := strings.IndexByte(raw[start:], '\'')
			if end < 0 {
				return nil, false
			}
			seg = raw[start : start+end]
			i = start + end + 1
		default:
			start := i
			for i < len(raw) && isTOMLBareKeyChar(raw[i]) {
				i++
			}
			if i == start {
				return nil, false
			}
			seg = raw[start:i]
		}
		segs = append(segs, seg)
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i == len(raw) {
			break
		}
		if raw[i] != '.' {
			return nil, false
		}
		i++
		if i >= len(raw) {
			return nil, false
		}
	}
	return segs, len(segs) > 0
}

func isTOMLBareKeyChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
}

func unescapeTOMLBasic(s string) (rune, int, bool) {
	switch s[0] {
	case '"':
		return '"', 1, true
	case '\\':
		return '\\', 1, true
	case 'b':
		return '\b', 1, true
	case 'f':
		return '\f', 1, true
	case 'n':
		return '\n', 1, true
	case 'r':
		return '\r', 1, true
	case 't':
		return '\t', 1, true
	case 'u', 'U':
		n := 4
		if s[0] == 'U' {
			n = 8
		}
		if len(s) < 1+n {
			return 0, 0, false
		}
		v, err := strconv.ParseUint(s[1:1+n], 16, 32)
		if err != nil || !utf8.ValidRune(rune(v)) {
			return 0, 0, false
		}
		return rune(v), 1 + n, true
	default:
		return 0, 0, false
	}
}

type tomlQuote uint8

const (
	tomlQuoteNone tomlQuote = iota
	tomlQuoteBasic
	tomlQuoteLiteral
	tomlQuoteMultiBasic
	tomlQuoteMultiLiteral
)

type tomlDepth struct {
	bracket int
	brace   int
}

func scanTOMLLine(s string, q tomlQuote, depth tomlDepth) (tomlQuote, tomlDepth, bool) {
	for j := 0; j < len(s); {
		switch q {
		case tomlQuoteNone:
			switch {
			case s[j] == '#':
				return q, depth, true
			case strings.HasPrefix(s[j:], `"""`):
				q = tomlQuoteMultiBasic
				j += 3
			case strings.HasPrefix(s[j:], `'''`):
				q = tomlQuoteMultiLiteral
				j += 3
			case s[j] == '"':
				q = tomlQuoteBasic
				j++
			case s[j] == '\'':
				q = tomlQuoteLiteral
				j++
			case s[j] == '[':
				depth.bracket++
				j++
			case s[j] == ']':
				depth.bracket--
				j++
				if depth.bracket < 0 {
					return q, depth, false
				}
			case s[j] == '{':
				depth.brace++
				j++
			case s[j] == '}':
				depth.brace--
				j++
				if depth.brace < 0 {
					return q, depth, false
				}
			default:
				j++
			}
		case tomlQuoteBasic:
			if s[j] == '\\' {
				if j+1 >= len(s) {
					return q, depth, false
				}
				j += 2
				continue
			}
			if s[j] == '"' {
				q = tomlQuoteNone
			}
			j++
		case tomlQuoteLiteral:
			if s[j] == '\'' {
				q = tomlQuoteNone
			}
			j++
		case tomlQuoteMultiBasic:
			if s[j] == '\\' {
				if j+1 < len(s) {
					j += 2
				} else {
					j++
				}
				continue
			}
			if strings.HasPrefix(s[j:], `"""`) {
				extra := 0
				for extra < 2 && j+3+extra < len(s) && s[j+3+extra] == '"' {
					extra++
				}
				q = tomlQuoteNone
				j += 3 + extra
				continue
			}
			j++
		case tomlQuoteMultiLiteral:
			if strings.HasPrefix(s[j:], `'''`) {
				extra := 0
				for extra < 2 && j+3+extra < len(s) && s[j+3+extra] == '\'' {
					extra++
				}
				q = tomlQuoteNone
				j += 3 + extra
				continue
			}
			j++
		}
	}
	if q == tomlQuoteBasic || q == tomlQuoteLiteral {
		return q, depth, false
	}
	return q, depth, true
}
