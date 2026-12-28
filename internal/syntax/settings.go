package syntax

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Setting is a section heading (including its brackets) or a key and
// its value, including any continuation lines.
type Setting struct {
	Heading, Key, Value string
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
		if m := heading.FindStringSubmatch(text); m != nil {
			visit(Setting{Heading: m[1]})
			continue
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
		visit(Setting{Key: strings.TrimSpace(text[:at]), Value: value})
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
	if !strings.HasPrefix(value, "[") && !strings.HasPrefix(value, `"""`) && !strings.HasPrefix(value, `'''`) {
		return 0, true
	}
	q, depth, ok := scanTOMLLine(value, tomlQuoteNone, 0)
	if !ok {
		return 0, false
	}
	n := 0
	for q != tomlQuoteNone || depth > 0 {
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

type tomlQuote uint8

const (
	tomlQuoteNone tomlQuote = iota
	tomlQuoteBasic
	tomlQuoteLiteral
	tomlQuoteMultiBasic
	tomlQuoteMultiLiteral
)

func scanTOMLLine(s string, q tomlQuote, depth int) (tomlQuote, int, bool) {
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
				depth++
				j++
			case s[j] == ']':
				depth--
				j++
				if depth < 0 {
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
