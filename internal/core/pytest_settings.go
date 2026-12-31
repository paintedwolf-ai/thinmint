package core

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
)

type pytestConfigSpec struct {
	name       string
	toml       bool
	alwaysHits bool
	iniSection string
}

// pytestConfigFiles lists pytest's configuration files in the exact precedence
// order documented in pytest's reference/customize and config/findpaths.py.
var pytestConfigFiles = []pytestConfigSpec{
	{name: "pytest.toml", toml: true, alwaysHits: true},
	{name: ".pytest.toml", toml: true, alwaysHits: true},
	{name: "pytest.ini", alwaysHits: true, iniSection: "pytest"},
	{name: ".pytest.ini", alwaysHits: true, iniSection: "pytest"},
	{name: "pyproject.toml", toml: true},
	{name: "tox.ini", iniSection: "pytest"},
	{name: "setup.cfg", iniSection: "tool:pytest"},
}

type pytestParseResult struct {
	patterns    []string
	hasPatterns bool
	found       bool
	notice      *Unread
}

func loadPytestSettings(root string) ([]string, bool, *Unread) {
	for _, spec := range pytestConfigFiles {
		data, err := readRegularFile(root, spec.name)
		if errors.Is(err, errMissing) {
			continue
		}
		if err != nil {
			return nil, false, pytestNotJudged(spec.name, fmt.Sprintf("cannot read pytest settings: %v", err))
		}
		if !utf8.Valid(data) {
			return nil, false, pytestNotJudged(spec.name, "invalid UTF-8 in pytest settings")
		}
		var res pytestParseResult
		if spec.toml {
			res = parsePytestTOML(spec.name, data, spec.alwaysHits)
		} else {
			res = parsePytestINI(spec.name, data, spec.iniSection, spec.alwaysHits)
		}
		if res.notice != nil {
			return nil, false, res.notice
		}
		if res.found {
			for _, pat := range res.patterns {
				if strings.HasPrefix(pat, "/") {
					return nil, false, pytestNotJudged(spec.name, fmt.Sprintf("absolute python_files pattern %q depends on checkout path", pat))
				}
			}
			return res.patterns, res.hasPatterns, nil
		}
	}
	return nil, false, nil
}

func pytestNotJudged(file, reason string) *Unread {
	return &Unread{
		Path:      file,
		Reason:    reason,
		NotJudged: true,
	}
}

func parsePytestTOML(name string, data []byte, alwaysHits bool) pytestParseResult {
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid TOML: %v", err))}
	}
	if alwaysHits {
		// pytest.toml / .pytest.toml always count even when empty.
		raw, ok := doc["pytest"]
		if !ok {
			return pytestParseResult{found: true}
		}
		tbl, ok := raw.(map[string]any)
		if !ok {
			return pytestParseResult{found: true, notice: pytestNotJudged(name, "[pytest] must be a table")}
		}
		pats, hasPats, notice := extractTOMLStringList(name, tbl, false)
		return pytestParseResult{patterns: pats, hasPatterns: hasPats, found: true, notice: notice}
	}
	// pyproject.toml
	rawTool, ok := doc["tool"]
	if !ok {
		return pytestParseResult{}
	}
	tool, ok := rawTool.(map[string]any)
	if !ok {
		return pytestParseResult{found: true, notice: pytestNotJudged(name, "[tool] must be a table")}
	}
	rawPytest, ok := tool["pytest"]
	if !ok {
		return pytestParseResult{}
	}
	pytestTbl, ok := rawPytest.(map[string]any)
	if !ok {
		return pytestParseResult{found: true, notice: pytestNotJudged(name, "[tool.pytest] must be a table")}
	}
	if len(pytestTbl) == 0 {
		// An empty [tool.pytest] table does not count in pytest; the next file decides.
		return pytestParseResult{}
	}
	rawIni, hasIni := pytestTbl["ini_options"]
	if hasIni {
		iniTbl, ok := rawIni.(map[string]any)
		if !ok {
			return pytestParseResult{found: true, notice: pytestNotJudged(name, "[tool.pytest.ini_options] must be a table")}
		}
		if len(iniTbl) > 0 || len(pytestTbl) == 1 {
			// Non-empty [tool.pytest.ini_options] decides regardless of sibling tables;
			// an empty [tool.pytest.ini_options] alone still counts with defaults.
			pats, hasPats, notice := extractTOMLStringList(name, iniTbl, true)
			return pytestParseResult{patterns: pats, hasPatterns: hasPats, found: true, notice: notice}
		}
	}
	pats, hasPats, notice := extractTOMLStringList(name, pytestTbl, false)
	return pytestParseResult{patterns: pats, hasPatterns: hasPats, found: true, notice: notice}
}

func extractTOMLStringList(name string, tbl map[string]any, allowString bool) ([]string, bool, *Unread) {
	raw, ok := tbl["python_files"]
	if !ok {
		return nil, false, nil
	}
	switch v := raw.(type) {
	case []any:
		pats := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false, pytestNotJudged(name, "python_files entries must be strings")
			}
			if s != "" {
				pats = append(pats, s)
			}
		}
		return pats, true, nil
	case string:
		if !allowString {
			return nil, false, pytestNotJudged(name, "python_files must be a list of strings")
		}
		pats, err := splitPytestArgs(v)
		if err != nil {
			return nil, false, pytestNotJudged(name, fmt.Sprintf("invalid python_files value: %v", err))
		}
		return pats, true, nil
	default:
		if allowString {
			return nil, false, pytestNotJudged(name, "python_files must be a string or list of strings")
		}
		return nil, false, pytestNotJudged(name, "python_files must be a list of strings")
	}
}

// parsePytestINI parses pytest.ini, .pytest.ini, tox.ini, and setup.cfg
// following pytest-dev/iniconfig's rules across the whole file: a leading
// UTF-8 BOM is stripped, '#' or ';' comments after section headers, '=' or ':'
// key/value separators, and indented continuation lines. Inline comments after
// values are preserved, matching iniconfig.IniConfig. Bare CR and CRLF are
// normalized to LF; other Python splitlines separators return a NotJudged
// notice, except that a line holding only form feeds ('\x0c') and whitespace
// is blank and accepted. Syntax errors, duplicate sections, duplicate keys,
// unexpected continuations, and lines without '=' or ':' anywhere in the file
// return a NotJudged notice because iniconfig rejects them.
func parsePytestINI(name string, data []byte, targetSection string, alwaysHits bool) pytestParseResult {
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, r := range text {
		switch r {
		case '\x0b', '\x1c', '\x1d', '\x1e', '\u0085', '\u2028', '\u2029':
			return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("unsupported line separator U+%04X in INI", r))}
		}
	}
	lines := strings.Split(text, "\n")
	sections := map[string]map[string]bool{}
	curSection := ""
	curKey := ""
	sawSection := false
	hasPythonFiles := false
	pythonFilesBuf := ""

	for i, rawLine := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(rawLine)
		if strings.ContainsRune(rawLine, '\x0c') && trimmed != "" {
			return pytestParseResult{found: true, notice: pytestNotJudged(name, "unsupported line separator U+000C in INI")}
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if rawLine[0] == ' ' || rawLine[0] == '\t' {
			// Indented lines are continuations of the previous option, never keys or headers.
			if curSection == "" || curKey == "" {
				return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: unexpected value continuation", lineNo))}
			}
			if curSection == targetSection && curKey == "python_files" {
				pythonFilesBuf += " " + trimmed
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			closeIdx := strings.IndexByte(trimmed, ']')
			if closeIdx <= 0 {
				return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: malformed section header", lineNo))}
			}
			rest := strings.TrimSpace(trimmed[closeIdx+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") && !strings.HasPrefix(rest, ";") {
				return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: malformed section header", lineNo))}
			}
			section := trimmed[1:closeIdx]
			if _, dup := sections[section]; dup {
				return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: duplicate section %q", lineNo, section))}
			}
			sections[section] = map[string]bool{}
			curSection = section
			curKey = ""
			if section == targetSection {
				sawSection = true
			}
			continue
		}
		if curSection == "" {
			return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: line outside section", lineNo))}
		}
		key, val, ok := splitINIKV(trimmed)
		if !ok {
			return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: expected '=' or ':'", lineNo))}
		}
		if sections[curSection][key] {
			return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: duplicate key %q in [%s]", lineNo, key, curSection))}
		}
		sections[curSection][key] = true
		curKey = key
		if curSection == targetSection && key == "python_files" {
			hasPythonFiles = true
			pythonFilesBuf = val
		}
	}
	if hasPythonFiles {
		pats, err := splitPytestArgs(pythonFilesBuf)
		if err != nil {
			return pytestParseResult{found: true, notice: pytestNotJudged(name, fmt.Sprintf("invalid python_files value: %v", err))}
		}
		return pytestParseResult{patterns: pats, hasPatterns: true, found: true}
	}
	if alwaysHits || sawSection {
		return pytestParseResult{found: true}
	}
	return pytestParseResult{}
}

func splitINIKV(line string) (key, val string, ok bool) {
	eq := strings.IndexByte(line, '=')
	co := strings.IndexByte(line, ':')
	idx := -1
	switch {
	case eq >= 0 && co >= 0:
		idx = min(eq, co)
	case eq >= 0:
		idx = eq
	case co >= 0:
		idx = co
	default:
		return "", "", false
	}
	return strings.TrimSpace(line[:idx]), strings.TrimSpace(line[idx+1:]), true
}

func splitPytestArgs(s string) ([]string, error) {
	var out []string
	var cur strings.Builder
	inToken := false
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if quote == '"' {
			if c == '\\' && i+1 < len(s) && (s[i+1] == '"' || s[i+1] == '\\') {
				i++
				cur.WriteByte(s[i])
			} else if c == '"' {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		switch c {
		case '\\':
			if i+1 >= len(s) {
				return nil, fmt.Errorf("trailing backslash")
			}
			i++
			cur.WriteByte(s[i])
			inToken = true
		case '\'', '"':
			quote = c
			inToken = true
		case ' ', '\t', '\n', '\r':
			if inToken {
				out = append(out, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed quote")
	}
	if inToken {
		out = append(out, cur.String())
	}
	return out, nil
}
