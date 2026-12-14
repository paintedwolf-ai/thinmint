package analyze

import (
	"regexp"
	"strings"
)

var (
	failure  = regexp.MustCompile(`\.((Fatal|Error)f?|FailNow|Fail)\s*\(`)
	ident    = regexp.MustCompile(`^[A-Za-z_]\w*$`)
	matcher  = regexp.MustCompile(`(?s)^expect(?:\.soft)?\((.*)\)((?:\.(?:not|resolves|rejects))*)\.(to\w+)$`)
	goAssert = regexp.MustCompile(`^(?:assert|require)\.(\w+)$`)
	mockCall = regexp.MustCompile(`\.(?:mock(?:ReturnValue|ResolvedValue|Implementation)(?:Once)?|Return|returns|resolves)\s*\(`)
)

func trim(v string) string { return strings.Trim(strings.TrimSpace(v), "'\x22\x60") }
func (s source) extract(u *unit, n *node) bool {
	add := func(op, name string, args ...string) {
		u.events = append(u.events, event{location{s.path, line(n)}, op, name, args})
	}
	switch n.Kind() {
	case "short_var_declaration", "assignment_statement", "assignment", "variable_declarator", "var_spec", "let_declaration":
		l, r := field(n, "left"), field(n, "right")
		if l == nil {
			l = field(n, "name")
			if l == nil {
				l = field(n, "pattern")
			}
			r = field(n, "value")
		}
		lhs := strings.TrimSpace(strings.Split(s.text(l), ",")[0])
		if kind(r) == "expression_list" {
			r = r.NamedChild(0)
		}
		if r != nil {
			if strings.HasSuffix(lhs, ".return_value") {
				add("mock", strings.TrimSuffix(lhs, ".return_value"), s.text(r))
			}
			if ident.MatchString(lhs) && lhs != "_" {
				add("bind", lhs, s.text(r))
			}
		}
	case "if_statement":
		if s.lang == "go" {
			block := field(n, "consequence")
			if block != nil && failure.MatchString(s.text(block)) {
				for i := uint(0); i < block.NamedChildCount(); i++ {
					stmt := block.NamedChild(i)
					if stmt.Kind() == "statement_list" {
						for j := uint(0); j < stmt.NamedChildCount(); j++ {
							v := stmt.NamedChild(j)
							if v.Kind() == "expression_statement" && failure.MatchString(s.text(v)) {
								add("check", "failIf", s.text(field(n, "condition")))
								break
							}
						}
					}
					if stmt.Kind() == "expression_statement" && failure.MatchString(s.text(stmt)) {
						add("check", "failIf", s.text(field(n, "condition")))
						break
					}
				}
			}
		}
	case "assert_statement":
		if n.NamedChildCount() > 0 {
			add("check", "assert", s.text(n.NamedChild(0)))
		}
		return false
	case "macro_invocation":
		fn := s.text(field(n, "macro"))
		if strings.HasPrefix(fn, "assert") || strings.HasPrefix(fn, "debug_assert") {
			a := n.NamedChild(n.NamedChildCount() - 1)
			if kind(a) == "token_tree" {
				add("check", fn, splitArgs(s.text(a)[1:len(s.text(a))-1])...)
			}
		}
		return false
	case "call", "call_expression":
		fn := s.text(field(n, "function"))
		a := field(n, "arguments")
		if fn == "" || a == nil {
			return true
		}
		if m := matcher.FindStringSubmatch(fn); m != nil {
			observed := splitArgs(m[1])
			if len(observed) > 0 {
				add("check", m[2]+"."+m[3], append([]string{observed[0]}, s.arguments(a)...)...)
			}
			return false
		}
		if m := goAssert.FindStringSubmatch(fn); m != nil && s.lang == "go" {
			args := s.arguments(a)
			if len(args) > 1 {
				add("check", m[1], args[1:]...)
			}
			return false
		}
		if strings.HasPrefix(fn, "self.assert") || strings.HasPrefix(fn, "assert.") || fn == "assert" {
			add("check", strings.TrimPrefix(fn, "self."), s.arguments(a)...)
			return false
		}
		if strings.Contains(fn, ".assert_called") || strings.HasSuffix(fn, ".assert_not_called") {
			add("check", "interaction", fn)
			return false
		}
		if mockCall.MatchString(s.text(n)) {
			add("mock", strings.Split(fn, ".")[0], s.arguments(a)...)
		}
		if ident.MatchString(fn) && fn != "expect" && fn != "string" && fn != "len" {
			add("call", fn, s.arguments(a)...)
		}
	case "return_statement", "return_expression":
		if n.NamedChildCount() == 1 {
			add("return", "", s.text(n.NamedChild(0)))
		}
	case "string", "raw_string_literal", "interpreted_string_literal", "string_literal", "template_string":
		return false
	}
	return true
}

// Split macro operands while retaining nested calls and quoted commas.
func splitArgs(v string) []string {
	var out []string
	start, level := 0, 0
	var quote rune
	escape := false
	for i, c := range v {
		if quote != 0 {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '"', 39, 96:
			quote = c
		case '(', '[', '{':
			level++
		case ')', ']', '}':
			if level == 0 {
				if tail := strings.TrimSpace(v[start:i]); tail != "" {
					out = append(out, tail)
				}
				return out
			}
			level--
		case ',':
			if level == 0 {
				out = append(out, strings.TrimSpace(v[start:i]))
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(v[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}
