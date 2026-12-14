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
	name, lang, scope        string
	params                   []string
	events                   []event
	unknown, broken, skipped bool
}
type event struct {
	bare     bool
	variant  string
	at       location
	op, name string
	args     []term
	expr     string
}

var (
	testAttr = regexp.MustCompile(`#\[(?:[\w:]+::)?(?:test|rstest)(?:\(|\])`)
	jsTest   = regexp.MustCompile(`^(?:(?:xit|xtest|it|test)(?:\.(?:skip|only|concurrent|each|todo|serial|fixme))*(?:\(.*\))?|\w+\.test)$`)
	subtest  = regexp.MustCompile(`^\w+\.Run$`)
	goTest   = regexp.MustCompile(`^Test(?:[^a-z]|$)`)
)

func (s source) preceding(n *node) string {
	var a []string
	for p := n.PrevNamedSibling(); p != nil && p.EndPosition().Row+1 >= n.StartPosition().Row; p = p.PrevNamedSibling() {
		switch p.Kind() {
		case "attribute_item":
			a = append(a, s.text(p))
		default:
			return strings.Join(a, " ")
		}
		n = p
	}
	return strings.Join(a, " ")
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
		return name, body, testAttr.MatchString(s.preceding(n))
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
		for _, decl := range children(root) {
			if kind(decl) == "package_clause" {
				scope = filepath.Dir(s.path) + ":" + s.text(decl)
				break
			}
		}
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
		u := unit{location: location{s.path, line(n)}, scope: scope, lang: s.lang, params: s.params(n), broken: body.HasError()}
		if test {
			u.name = name
			fn := s.text(field(n, "function"))
			switch fn {
			case "it.skip", "test.skip", "xit", "xtest", "it.todo", "test.todo":
				u.skipped = true
			}
			if s.lang == "rs" {
				u.skipped = strings.Contains(s.preceding(n), "#[ignore]")
			}
			if s.lang == "py" && kind(n.Parent()) == "decorated_definition" {
				for _, dec := range children(n.Parent()) {
					if kind(dec) != "decorator" {
						continue
					}
					item := dec.NamedChild(0)
					if kind(item) == "call" {
						item = field(item, "function")
					}
					switch s.text(item) {
					case "pytest.mark.skip", "unittest.skip", "pytest.mark.skipif":
						u.skipped = true
					}
				}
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
						if e.op == "bind" {
							bindings = append(bindings, e)
						}
					}
					collect(c, name, bindings)
					return false
				}
			case "comment", "line_comment":
				return false

			case "function_definition", "function_item":
				return false
			}
			return s.extract(&u, c, body)
		})
		if test || len(u.events) > 0 || u.unknown {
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
