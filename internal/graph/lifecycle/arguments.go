package lifecycle

import (
	"regexp"
	"strings"
)

const simpleText = `(?:"[^"\\\n]*"|'[^'\n]*')`

var (
	textList = regexp.MustCompile(`^\[\s*(?:` + simpleText + `\s*,\s*)*(?:` + simpleText + `\s*)?\]$`)
	wordPart = regexp.MustCompile(`^(?:` + simpleText + `|[^\s'"\\]+)`)
)

// arguments keeps each TOML list item intact. A string instead holds a
// command line. Only simple, unescaped words and quotes are understood.
func (o options) arguments(v option) ([]string, bool) {
	text := v.text
	if o.toml && !v.fixed {
		text = listText.ReplaceAllStringFunc(text, func(s string) string {
			if s[0] == '#' {
				return ""
			}
			return s
		})
		if !textList.MatchString(strings.TrimSpace(text)) {
			return nil, false
		}
		var args []string
		for _, m := range listText.FindAllStringSubmatch(text, -1) {
			args = append(args, m[1]+m[2])
		}
		return args, true
	}
	var args []string
	for text = strings.TrimSpace(text); text != ""; text = strings.TrimSpace(text) {
		var word strings.Builder
		for {
			part := wordPart.FindString(text)
			if part == "" {
				return nil, false
			}
			text = text[len(part):]
			if part[0] == '"' || part[0] == '\'' {
				part = part[1 : len(part)-1]
			}
			word.WriteString(part)
			if text == "" || strings.ContainsRune(" \r\t\n", rune(text[0])) {
				break
			}
		}
		args = append(args, word.String())
	}
	return args, true
}

func flagValue(args []string, flag, want string) (answer, bool) {
	var result answer
	found := false
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		name, value, attached := strings.Cut(args[i], "=")
		if name != flag {
			continue
		}
		if !attached {
			i++
			if i == len(args) || strings.HasPrefix(args[i], "-") {
				return unsettled, true
			}
			value = args[i]
		}
		if value == "" {
			return unsettled, true
		}
		result, found = settled(value == want), true
	}
	return result, found
}
