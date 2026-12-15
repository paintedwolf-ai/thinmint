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
	case "assertIsInstance", "assertNotIsInstance", "toBeInstanceOf":
		if len(args) >= 2 && positional(args[:2]) {
			return typeCheck(s.term(args[0], 0), s.term(args[1], 0), name == "assertNotIsInstance")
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
	case "Contains", "Containsf", "toContain", "toHaveTextContent", "NotContains", "NotContainsf":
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
	case "assertIsNone", "toBeNull", "toBeUndefined":
		x.name = "equal"
		x.args = []term{s.term(args[0], 0), {kind: "null", at: s.span(args[0])}}
		if name == "toBeUndefined" {
			x.args[1].raw = "undefined"
		}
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
	case "assert_ne", "debug_assert_ne", "notEqual", "notStrictEqual", "notDeepStrictEqual", "assertNotEqual":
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
	switch x.name {
	case "equal", "not_equal", "identity", "nonidentity":
		if len(args) >= 2 && s.lang != "go" && len(x.args) == 2 && x.args[1].kind != "null" {
			if c, ok := s.projectedType(args[0], args[1], x.name == "not_equal" || x.name == "nonidentity"); ok {
				return c
			}
		}
	}
	if name == "toBe" || name == "strictEqual" || name == "notStrictEqual" {
		x.variant = "reference"
	}
	if x.name == "not_equal" || x.name == "nonidentity" {
		x.nullExclusion()
	}
	if name == "NotContains" || name == "NotContainsf" || name == "assertNotIn" {
		x.name = "excludes"
	}
	return x
}
func (s source) rustCheck(n *node, name string) event {
	return s.rustOperands(n, name, 0)
}
func (s source) rustOperands(n *node, name string, arity int) event {
	// Rust exposes token trees for macro bodies. Reparse operands as an argument
	// list in the Rust grammar rather than splitting on commas.
	group := n.NamedChild(n.NamedChildCount() - 1)
	raw := s.text(group)
	if len(raw) < 2 || len(raw) > 65536 {
		return event{op: "check", name: "condition"}
	}
	data := []byte("fn thinmint(){observe(" + raw[1:len(raw)-1] + ");}")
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
				args := children(field(c, "arguments"))
				if arity != 0 && len(args) != arity {
					return false
				}
				out = sub.check(name, args)
				if name == "assert" || name == "debug_assert" {
					if x, ok := sub.variantCheck(args); ok {
						out = x
					}
				}
				// Macro operands were parsed in a synthetic context. Never publish
				// synthetic offsets as source positions.
				var retarget func([]term)
				retarget = func(args []term) {
					for i := range args {
						at := args[i].at
						base := s.span(group)
						const prefix = "fn thinmint(){observe("
						if out.name == "variant" || at.Start < len(prefix) || at.End > len(prefix)+len(raw)-2 {
							args[i].at = base
						} else {
							delta := base.Start + 1 - len(prefix)
							at.Start += delta
							at.End += delta
							if at.Line == 1 {
								at.Column += base.Column - len(prefix)
							}
							at.Line += base.Line - 1
							args[i].at = at
						}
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
	prefix, method, _ := strings.Cut(name, ".")
	switch {
	case s.lang == "go":
		return true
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
