package lifecycle

import (
	"path"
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

func splitSettingKey(key string) (section, field string, ok bool) {
	i := strings.LastIndexByte(key, '.')
	if i < 0 {
		return "", "", false
	}
	return key[:i], key[i+1:], true
}

func isOptionKey(key string) bool {
	_, field, ok := splitSettingKey(key)
	return ok && (field == "addopts" || field == "opts")
}

func isToxCommandKey(key string) bool {
	sec, field, ok := splitSettingKey(key)
	if !ok {
		return false
	}
	if sec != "testenv" && !strings.HasPrefix(sec, "testenv:") {
		return false
	}
	return field == "commands" || field == "commands_pre" || field == "commands_post"
}

var pythonExeName = regexp.MustCompile(`^python[\d.]*$`)

func isPythonExe(arg string) bool {
	return pythonExeName.MatchString(path.Base(arg))
}

func selectedCommands(set options, text, opt string) markReads {
	var out markReads
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if args, known := set.arguments(option{text: line, fixed: true}); known {
			if opt == "-m" && len(args) >= 3 && isPythonExe(args[0]) && args[1] == "-m" {
				args = args[3:]
			}
			out.add(selectedArgs(args, opt))
		} else {
			out.add(selected(line, opt))
			if strings.Contains(line, opt) {
				out.any = true
			}
		}
	}
	return out
}

func selectedArgs(args []string, opt string) markReads {
	var out markReads
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		var text string
		switch {
		case arg == opt:
			if i+1 >= len(args) {
				out.any = true
				continue
			}
			i++
			text = args[i]
		case strings.HasPrefix(arg, opt+"="):
			text = arg[len(opt)+1:]
		case len(opt) == 2 && opt[0] == '-' && opt[1] != '-' && strings.HasPrefix(arg, opt):
			text = arg[len(opt):]
		default:
			continue
		}
		out.any = out.any || text == "" || unreadable.MatchString(text)
		out.names = append(out.names, markName.FindAllString(text, -1)...)
	}
	return out
}
