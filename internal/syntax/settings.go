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
		if n := continuations(value, lines[i+1:], toml); n > 0 {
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
func continuations(value string, lines []string, toml bool) int {
	if !toml {
		for i, line := range lines {
			if strings.TrimSpace(line) == "" || line[0] != ' ' && line[0] != '\t' {
				return i
			}
		}
		return len(lines)
	}
	for _, long := range []string{`"""`, `'''`} {
		if strings.HasPrefix(value, long) && strings.Count(value, long) == 1 {
			for i, line := range lines {
				if strings.Contains(line, long) {
					return i + 1
				}
			}
			return len(lines)
		}
	}
	n := 0
	if strings.HasPrefix(value, "[") {
		depth := func(s string) int { return strings.Count(s, "[") - strings.Count(s, "]") }
		for d := depth(value); d > 0 && n < len(lines); n++ {
			d += depth(lines[n])
		}
	}
	return n
}
