package core

import (
	"errors"
	"fmt"
	"strings"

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

func loadPytestSettings(root string) ([]string, *Unread) {
	for _, spec := range pytestConfigFiles {
		data, err := readRegularFile(root, spec.name)
		if errors.Is(err, errMissing) {
			continue
		}
		if err != nil {
			return nil, pytestNotJudged(spec.name, fmt.Sprintf("cannot read pytest settings: %v", err))
		}
		var (
			pats   []string
			found  bool
			notice *Unread
		)
		if spec.toml {
			pats, found, notice = parsePytestTOML(spec.name, data, spec.alwaysHits)
		} else {
			pats, found, notice = parsePytestINI(spec.name, data, spec.iniSection, spec.alwaysHits)
		}
		if notice != nil {
			return nil, notice
		}
		if found {
			return pats, nil
		}
	}
	return nil, nil
}

func pytestNotJudged(file, reason string) *Unread {
	return &Unread{
		Path:      file,
		Reason:    reason,
		NotJudged: true,
	}
}

func parsePytestTOML(name string, data []byte, alwaysHits bool) ([]string, bool, *Unread) {
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid TOML: %v", err))
	}
	if alwaysHits {
		// pytest.toml / .pytest.toml always count even when empty.
		raw, ok := doc["pytest"]
		if !ok {
			return nil, true, nil
		}
		tbl, ok := raw.(map[string]any)
		if !ok {
			return nil, true, pytestNotJudged(name, "[pytest] must be a table")
		}
		pats, notice := extractTOMLStringList(name, tbl, false)
		return pats, true, notice
	}
	// pyproject.toml
	rawTool, ok := doc["tool"]
	if !ok {
		return nil, false, nil
	}
	tool, ok := rawTool.(map[string]any)
	if !ok {
		return nil, true, pytestNotJudged(name, "[tool] must be a table")
	}
	rawPytest, ok := tool["pytest"]
	if !ok {
		return nil, false, nil
	}
	pytestTbl, ok := rawPytest.(map[string]any)
	if !ok {
		return nil, true, pytestNotJudged(name, "[tool.pytest] must be a table")
	}
	if len(pytestTbl) == 0 {
		// An empty [tool.pytest] table does not count in pytest; the next file decides.
		return nil, false, nil
	}
	rawIni, hasIni := pytestTbl["ini_options"]
	if hasIni {
		iniTbl, ok := rawIni.(map[string]any)
		if !ok {
			return nil, true, pytestNotJudged(name, "[tool.pytest.ini_options] must be a table")
		}
		hasOther := len(pytestTbl) > 1
		if !hasOther {
			// [tool.pytest.ini_options] alone counts even when empty; defaults hold.
			pats, notice := extractTOMLStringList(name, iniTbl, true)
			return pats, true, notice
		}
		if len(iniTbl) > 0 {
			return nil, true, pytestNotJudged(name, "both [tool.pytest] and [tool.pytest.ini_options] are present")
		}
	}
	pats, notice := extractTOMLStringList(name, pytestTbl, false)
	return pats, true, notice
}

func extractTOMLStringList(name string, tbl map[string]any, allowString bool) ([]string, *Unread) {
	raw, ok := tbl["python_files"]
	if !ok {
		return nil, nil
	}
	switch v := raw.(type) {
	case []any:
		pats := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, pytestNotJudged(name, "python_files entries must be strings")
			}
			if s != "" {
				pats = append(pats, s)
			}
		}
		return pats, nil
	case string:
		if !allowString {
			return nil, pytestNotJudged(name, "python_files must be a list of strings")
		}
		pats, err := splitPytestArgs(v)
		if err != nil {
			return nil, pytestNotJudged(name, fmt.Sprintf("invalid python_files value: %v", err))
		}
		return pats, nil
	default:
		if allowString {
			return nil, pytestNotJudged(name, "python_files must be a string or list of strings")
		}
		return nil, pytestNotJudged(name, "python_files must be a list of strings")
	}
}

// parsePytestINI parses pytest.ini, .pytest.ini, tox.ini, and setup.cfg
// following pytest-dev/iniconfig's rules across the whole file: '#' or ';'
// comments after section headers, '=' or ':' key/value separators, and
// indented continuation lines. Inline comments after values are preserved,
// matching iniconfig.IniConfig. Syntax errors, duplicate sections, duplicate
// keys, unexpected continuations, and lines without '=' or ':' anywhere in the
// file return a NotJudged notice because iniconfig rejects them.
func parsePytestINI(name string, data []byte, targetSection string, alwaysHits bool) ([]string, bool, *Unread) {
	lines := strings.Split(string(data), "\n")
	sections := map[string]map[string]bool{}
	curSection := ""
	curKey := ""
	sawSection := false
	hasPythonFiles := false
	pythonFilesBuf := ""

	for i, raw := range lines {
		lineNo := i + 1
		rawLine := strings.TrimSuffix(raw, "\r")
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if rawLine[0] == ' ' || rawLine[0] == '\t' {
			// Indented lines are continuations of the previous option, never keys or headers.
			if curSection == "" || curKey == "" {
				return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: unexpected value continuation", lineNo))
			}
			if curSection == targetSection && curKey == "python_files" {
				pythonFilesBuf += " " + trimmed
			}
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			closeIdx := strings.IndexByte(trimmed, ']')
			if closeIdx <= 0 {
				return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: malformed section header", lineNo))
			}
			rest := strings.TrimSpace(trimmed[closeIdx+1:])
			if rest != "" && !strings.HasPrefix(rest, "#") && !strings.HasPrefix(rest, ";") {
				return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: malformed section header", lineNo))
			}
			section := trimmed[1:closeIdx]
			if _, dup := sections[section]; dup {
				return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: duplicate section %q", lineNo, section))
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
			return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: line outside section", lineNo))
		}
		key, val, ok := splitINIKV(trimmed)
		if !ok {
			return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: expected '=' or ':'", lineNo))
		}
		if sections[curSection][key] {
			return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid INI at line %d: duplicate key %q in [%s]", lineNo, key, curSection))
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
			return nil, true, pytestNotJudged(name, fmt.Sprintf("invalid python_files value: %v", err))
		}
		return pats, true, nil
	}
	if alwaysHits || sawSection {
		return nil, true, nil
	}
	return nil, false, nil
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
