package graph

import "strings"

// Framework adapters select positional operands before discarding messages.
func (s source) check(name string, args []*node) event {
	x := event{op: "check", name: "condition"}
	if len(args) == 0 {
		return x
	}
	switch name {
	case "assert", "assertTrue", "True", "ok", "debug_assert":
		if (s.lang == "js" || s.lang == "ts" || s.lang == "tsx") && len(args) == 2 && kind(args[1]) == "regex" {
			c := s.predicate(args[0], false)
			if c.name == "truthy" {
				c.variant = "pattern_message"
				c.expr = ""
			}
			return c
		}
		return s.predicate(args[0], false)
	case "assertFalse", "False":
		return s.predicate(args[0], true)
	case "Equal", "Equalf":
		if len(args) > 1 {
			x.name = "equal"
			x.args = s.terms([]*node{args[1], args[0]}, 0)
		}
	case "toBe", "toEqual", "toStrictEqual", "assertEqual", "assert_eq", "debug_assert_eq", "equal", "strictEqual", "deepStrictEqual":
		if len(args) > 1 {
			x.name = "equal"
			x.args = s.terms(args[:2], 0)
		}
	case "toMatch", "assertRegex", "assertNotRegex":
		if len(args) >= 2 {
			x.name = "pattern"
			if name == "assertNotRegex" {
				x.variant = "negated"
			}
			x.args = s.terms(args[:2], 0)
		}
	case "Contains", "Containsf", "toContain", "toHaveTextContent", "NotContains":
		if len(args) > 1 {
			x.name = "contains"
			x.args = s.terms(args[:2], 0)
		}
	case "assertIn", "assertNotIn":
		if len(args) > 1 {
			x.name = "contains"
			x.args = s.terms([]*node{args[1], args[0]}, 0)
		}
	case "assertLess", "assertLessEqual", "assertGreater", "assertGreaterEqual":
		if len(args) >= 2 {
			x.name = map[string]string{"assertLess": "lt", "assertLessEqual": "le", "assertGreater": "gt", "assertGreaterEqual": "ge"}[name]
			x.args = s.terms(args[:2], 0)
		}
	case "assertIsNone", "toBeNull":
		x.name = "equal"
		x.args = []term{s.term(args[0], 0), {kind: "null", at: s.span(args[0])}}
	case "assertIs", "assertIsNot":
		if len(args) >= 2 {
			x.name = "identity"
			if name == "assertIsNot" {
				x.name = "nonidentity"
			}
			x.args = s.terms(args[:2], 0)
		}
	case "toBeFalsy":
		x.name = "falsy"
		x.args = s.terms(args[:1], 0)
	case "toBeGreaterThan", "toBeGreaterThanOrEqual", "toBeLessThan", "toBeLessThanOrEqual", "toHaveLength":
		if len(args) > 1 {
			x.name = map[string]string{"toBeGreaterThan": "gt", "toBeGreaterThanOrEqual": "ge", "toBeLessThan": "lt", "toBeLessThanOrEqual": "le", "toHaveLength": "length"}[name]
			x.args = s.terms(args[:2], 0)
		}
	case "Error", "Errorf":
		if s.lang == "go" {
			x.name = "present"
			x.variant = "error"
			x.args = s.terms(args[:1], 0)
		}
	case "toThrow", "toThrowError", "throws", "assertRaises", "Panics":
		if len(args) == 1 && ((s.lang == "go" && name == "Panics") || ((s.lang == "js" || s.lang == "ts" || s.lang == "tsx") && name != "assertRaises" && name != "Panics")) {
			return s.failureExit(args[0])
		}
		x.name = "throws"
		x.args = s.terms(args, 0)
	case "assert_ne", "debug_assert_ne", "notEqual", "assertNotEqual":
		if len(args) > 1 {
			x.name = "not_equal"
			x.args = s.terms(args[:2], 0)
		}
	case "toBeDefined", "assertIsNotNone", "NotNil", "NotNilf":
		if name == "toBeDefined" {
			x.variant = "defined"
		}
		x.name = "present"
		x.args = s.terms(args[:1], 0)
	case "toBeTruthy":
		x.name = "truthy"
		x.args = s.terms(args[:1], 0)
	case "toHaveBeenCalled", "toHaveBeenCalledOnce", "toHaveBeenCalledTimes", "toHaveBeenCalledWith", "assert_called", "assert_called_once", "assert_called_with", "assert_not_called":
		x.name = "interaction"
		x.bare = name == "toHaveBeenCalled" || name == "assert_called"
		x.args = s.terms(args, 0)
	}
	if name == "NotContains" || name == "assertNotIn" {
		x.name = "excludes"
	}
	return x
}
func (s source) rustCheck(n *node, name string) event {
	// Rust exposes token trees for macro bodies. Reparse operands as an argument
	// list in the Rust grammar rather than splitting on commas.
	group := n.NamedChild(n.NamedChildCount() - 1)
	raw := s.text(group)
	if len(raw) < 2 {
		return event{op: "check", name: "condition"}
	}
	data := []byte("fn thin(){observe(" + raw[1:len(raw)-1] + ");}")
	sub := source{path: s.path, lang: "rs", data: data}
	p := parsers{}
	defer p.close()
	tree, err := p.parse(sub)
	if err != nil {
		return event{op: "check", name: "condition"}
	}
	defer tree.Close()
	var out = event{op: "check", name: "condition"}
	if !tree.RootNode().HasError() {
		traverse(tree.RootNode(), func(c *node) bool {
			if kind(c) == "call_expression" {
				out = sub.check(name, children(field(c, "arguments")))
				// Macro operands were parsed in a synthetic context. Never publish
				// synthetic offsets as source positions.
				var retarget func([]term)
				retarget = func(args []term) {
					for i := range args {
						args[i].at = s.span(group)
						retarget(args[i].args)
					}
				}
				retarget(out.args)
				return false
			}
			return true
		})
	}
	return out
}
func (s source) call(n *node, add func(event)) bool {
	fn := field(n, "function")
	name := s.text(fn)
	args := children(field(n, "arguments"))
	if kind(fn) == "member_expression" {
		obj := field(fn, "object")
		negative := kind(obj) == "member_expression" && s.text(field(obj, "property")) == "not"
		if negative {
			obj = field(obj, "object")
		}
		if kind(obj) == "member_expression" && (s.text(field(obj, "property")) == "rejects" || s.text(field(obj, "property")) == "resolves") {
			obj = field(obj, "object")
		}
		if kind(obj) == "call_expression" && s.text(field(obj, "function")) == "expect" {
			observed := children(field(obj, "arguments"))
			if len(observed) > 0 {
				check := s.check(s.text(field(fn, "property")), append(observed[:1], args...))
				if negative {
					if check.name == "interaction" {
						check.variant = "negated"
					} else if s.text(field(fn, "property")) == "toBeNull" && check.name == "equal" {
						check.name = "present"
						check.args = check.args[:1]
					} else if check.name == "equal" {
						check.name = "not_equal"
					} else if check.name == "pattern" {
						check.variant = "negated"
					} else if check.name == "contains" {
						check.name = "excludes"
					} else {
						check.name = "condition"
						check.args = nil
					}
				}
				add(check)
			}
			return false
		}
	}
	prefix, method, _ := strings.Cut(name, ".")
	switch {
	case s.lang == "go" && (prefix == "assert" || prefix == "require") && len(args) > 0:
		add(s.check(method, args[1:]))
		return false
	case prefix == "self" && strings.HasPrefix(method, "assert"):
		add(s.check(method, args))
		return false
	case name == "assert" || prefix == "assert" && method != "":
		if method == "" {
			method = name
		}
		add(s.check(method, args))
		return false
	case method == "assert_called" || method == "assert_called_with" || method == "assert_not_called" || method == "assert_called_once":
		add(event{op: "check", name: "interaction", args: append([]term{s.term(fn.NamedChild(0), 0)}, s.terms(args, 0)...), bare: method == "assert_called"})
		return false
	}
	return true
}
