package analyze

import (
	"path/filepath"
	"regexp"
	"strings"
)

type location struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}
type unit struct {
	location
	name, lang, scope               string
	params                          []string
	events                          []event
	incident, loop, broken, skipped bool
}
type event struct {
	at       location
	op, name string
	args     []string
}

var (
	skipMarker = regexp.MustCompile(`(?:\.skip\b|\.todo\b|^xit$|^xtest$|#\[ignore|@(?:unittest\.|pytest\.mark\.)?skip)`)
	marker     = regexp.MustCompile(`(?i)regression|\brepro(?:duce[rs]?)?\b|\b(?:issue|bug|fixes|pr)\s*#?\d+|#\d{3,}`)
	testAttr   = regexp.MustCompile(`#\[(?:[\w:]+::)?(?:test|rstest)(?:\(|\])`)
	jsTest     = regexp.MustCompile(`^(?:(?:xit|xtest|it|test)(?:\.(?:skip|only|concurrent|each|todo|serial|fixme))*(?:\(.*\))?|\w+\.test)$`)
	subtest    = regexp.MustCompile(`^\w+\.Run$`)
	goTest     = regexp.MustCompile(`^Test(?:[^a-z]|$)`)
)

func (s source) preceding(n *node) string {
	var a []string
	for p := n.PrevNamedSibling(); p != nil && p.EndPosition().Row+1 >= n.StartPosition().Row; p = p.PrevNamedSibling() {
		switch p.Kind() {
		case "comment", "line_comment", "block_comment", "attribute_item":
			a = append(a, s.text(p))
		default:
			return strings.Join(a, " ")
		}
		n = p
	}
	return strings.Join(a, " ")
}
func (s source) arguments(n *node) []string {
	var args []string
	if n != nil {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() != "comment" {
				args = append(args, s.text(c))
			}
		}
	}
	return args
}
func (s source) params(n *node) []string {
	p := field(n, "parameters")
	if p == nil {
		return nil
	}
	var args []string
	for i := uint(0); i < p.NamedChildCount(); i++ {
		a := p.NamedChild(i)
		switch s.lang {
		case "go":
			for j := uint(0); j+1 < a.NamedChildCount(); j++ {
				args = append(args, s.text(a.NamedChild(j)))
			}
		case "rs":
			args = append(args, s.text(field(a, "pattern")))
		default:
			v := s.text(a)
			if a.Kind() != "identifier" && a.NamedChildCount() > 0 {
				v = s.text(a.NamedChild(0))
			}
			args = append(args, v)
		}
	}
	return args
}
func (s source) function(n *node) (string, *node, bool) {
	name := s.text(field(n, "name"))
	body := field(n, "body")
	switch n.Kind() {
	case "function_declaration", "method_declaration":
		return name, body, s.lang == "go" && goTest.MatchString(name)
	case "function_definition":
		return name, body, strings.HasPrefix(name, "test")
	case "function_item":
		return name, body, testAttr.MatchString(s.preceding(n)) || strings.Contains("/"+s.path, "/tests/") && strings.HasPrefix(name, "test_")
	case "call_expression":
		fn := s.text(field(n, "function"))
		if s.lang == "go" {
			if !subtest.MatchString(fn) {
				return "", nil, false
			}
		} else if s.lang == "rs" || !jsTest.MatchString(fn) {
			return "", nil, false
		}
		a := field(n, "arguments")
		if a == nil || a.NamedChildCount() < 2 {
			return "", nil, false
		}
		for i := uint(1); i < a.NamedChildCount(); i++ {
			cb := a.NamedChild(i)
			switch cb.Kind() {
			case "func_literal", "arrow_function", "function_expression":
				return trim(s.text(a.NamedChild(0))), field(cb, "body"), true
			}
		}
	}
	return "", nil, false
}

func (s source) discover(root *node) []unit {
	var result []unit
	scope := s.path
	if s.lang == "go" {
		scope = filepath.Dir(s.path) + ":" + s.text(root.NamedChild(0))
	}
	var collect func(*node, string, []event)
	collect = func(n *node, prefix string, setup []event) {
		name, body, test := s.function(n)
		if body == nil {
			return
		}
		if test && prefix != "" {
			name = prefix + "/" + name
		}
		u := unit{location: location{s.path, line(n)}, scope: scope, lang: s.lang, params: s.params(n), incident: marker.MatchString(name + " " + s.preceding(n)), broken: body.HasError()}
		if test {
			u.name = name
			fn := s.text(field(n, "function"))
			u.skipped = skipMarker.MatchString(fn) || s.lang == "rs" && skipMarker.MatchString(s.preceding(n))
			if s.lang == "py" && kind(n.Parent()) == "decorated_definition" {
				u.skipped = skipMarker.MatchString(string(s.data[n.Parent().StartByte():n.StartByte()]))
			}
		} else {
			u.name = "@" + name
		}
		u.events = append(u.events, setup...)
		traverse(body, func(c *node) bool {
			switch c.Kind() {
			case "call_expression", "call":
				fn := s.text(field(c, "function"))
				if fn == "t.Skip" || fn == "t.Skipf" || fn == "t.SkipNow" || fn == "pytest.skip" || fn == "self.skipTest" {
					u.skipped = true
				}
				if _, nested, ok := s.function(c); ok && nested != nil {
					var bindings []event
					for _, e := range u.events {
						if e.op == "bind" || e.op == "mock" {
							bindings = append(bindings, e)
						}
					}
					collect(c, name, bindings)
					return false
				}
			case "comment", "line_comment":
				u.incident = u.incident || marker.MatchString(s.text(c))
				return false
			case "for_statement", "for_in_statement", "while_statement", "for_expression":
				u.loop = true
			case "function_definition", "function_item":
				return false
			}
			return s.extract(&u, c)
		})
		if test || len(u.events) > 0 {
			result = append(result, u)
		}
	}
	traverse(root, func(n *node) bool {
		switch n.Kind() {
		case "function_item", "function_definition", "method_declaration", "function_declaration":
			collect(n, "", nil)
			return false
		case "call_expression":
			if _, _, ok := s.function(n); ok {
				collect(n, "", nil)
				return false
			}
		}
		return true
	})
	return result
}
