package graph

// Web bindings are scoped to one parse. An empty declaration blocks an outer
// matcher, even if the local declaration appears after the use.
type webKey struct {
	scope uintptr
	name  string
}
type webBinding struct {
	role  string
	value *node
}
type webFile struct {
	names map[webKey]webBinding
	hooks map[uintptr]event
	tape  bool
}

func webScope(n *node) *node {
	for ; n != nil; n = n.Parent() {
		switch kind(n) {
		case "program", "statement_block", "arrow_function", "function_expression", "function_declaration", "catch_clause", "for_in_statement", "for_statement":
			return n
		}
	}
	return nil
}

func (s source) webIndex(root *node) {
	w := &webFile{names: map[webKey]webBinding{}, hooks: map[uintptr]event{}}
	s.bindings.web = w
	var declare func(*node, *node, webBinding)
	declare = func(scope, n *node, b webBinding) {
		if n == nil || scope == nil {
			return
		}
		switch kind(n) {
		case "object_pattern", "array_pattern":
			for _, part := range children(n) {
				declare(scope, part, webBinding{})
			}
			return
		case "pair_pattern":
			declare(scope, field(n, "value"), webBinding{})
			return
		case "assignment_pattern", "object_assignment_pattern":
			declare(scope, field(n, "left"), webBinding{})
			return
		}
		key := webKey{scope.Id(), s.text(n)}
		if _, duplicate := w.names[key]; duplicate {
			b = webBinding{}
		}
		w.names[key] = b
	}
	// All bindings are indexed before resolving immutable aliases and callbacks.
	var writes, calls []*node
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "import_statement":
			mod := trim(s.text(field(n, "source")))
			traverse(n, func(c *node) bool {
				switch kind(c) {
				case "import_specifier":
					name := field(c, "name")
					local := field(c, "alias")
					if local == nil {
						local = name
					}
					role := ""
					switch mod {
					case "@jest/globals", "vitest", "@playwright/test", "bun:test":
						if s.text(name) == "expect" {
							role = "expect"
						}
					case "chai":
						if s.text(name) == "assert" {
							role = "assert"
						}
					case "@testing-library/react", "@testing-library/dom":
						if s.text(name) == "render" || s.text(name) == "screen" {
							role = s.text(name)
						}
					}
					declare(root, local, webBinding{role: role})
				case "identifier":
					if kind(c.Parent()) == "import_clause" || kind(c.Parent()) == "namespace_import" {
						role := ""
						if mod == "tape" && kind(c.Parent()) == "import_clause" {
							role = "tape"
							w.tape = true
						}
						if (mod == "assert" || mod == "node:assert" || mod == "node:assert/strict") && kind(c.Parent()) == "import_clause" {
							role = "assert"
						}
						declare(root, c, webBinding{role: role})
					}
				}
				return true
			})
			return false
		case "variable_declarator":
			var b webBinding
			if kind(n.Parent()) == "lexical_declaration" && s.text(n.Parent().Child(0)) == "const" {
				b.value = field(n, "value")
			}
			scope := webScope(n)
			if kind(n.Parent()) == "variable_declaration" {
				for scope != nil && kind(scope) != "program" && kind(scope) != "function_declaration" && kind(scope) != "function_expression" && kind(scope) != "arrow_function" {
					scope = webScope(scope.Parent())
				}
			}
			declare(scope, field(n, "name"), b)
		case "function_declaration", "function_expression", "arrow_function", "catch_clause":
			if name := field(n, "name"); name != nil {
				scope := n
				if kind(n) == "function_declaration" {
					scope = webScope(n.Parent())
				}
				declare(scope, name, webBinding{})
			}
			declare(n, field(n, "parameter"), webBinding{})
			for _, p := range children(field(n, "parameters")) {
				if x := field(p, "pattern"); x != nil {
					p = x
				}
				declare(n, p, webBinding{})
			}
		case "assignment_expression", "augmented_assignment_expression", "update_expression":
			if lhs := n.NamedChild(0); kind(lhs) == "identifier" {
				writes = append(writes, lhs)
			}
		case "for_in_statement":
			declare(n, field(n, "left"), webBinding{})
		case "call_expression":
			if kind(field(n, "function")) == "identifier" {
				calls = append(calls, n)
			}
		}
		return true
	})
	for _, call := range calls {
		fn := field(call, "function")
		switch s.text(fn) {
		case "beforeEach", "afterEach", "beforeAll", "afterAll":
			if scope := webScope(call); scope != nil {
				w.hooks[scope.Id()] = event{op: "unknown", at: s.span(call), name: "fixture hook"}
			}
		}
		args := field(call, "arguments")
		if args == nil || args.NamedChildCount() < 2 {
			continue
		}
		cb := args.NamedChild(args.NamedChildCount() - 1)
		if kind(cb) != "arrow_function" && kind(cb) != "function_expression" {
			continue
		}
		if s.webRole(fn, 0) != "tape" {
			continue
		}
		w.tape = true
		param := field(cb, "parameter")
		if params := children(field(cb, "parameters")); len(params) == 1 {
			param = params[0]
			if part := field(param, "pattern"); part != nil {
				param = part
			}
		}
		if kind(param) == "identifier" {
			w.names[webKey{cb.Id(), s.text(param)}] = webBinding{role: "tape-handle"}
		}
	}
	for _, lhs := range writes {
		if key, _, ok := s.webLookup(lhs); ok {
			w.names[key] = webBinding{}
		}
	}
}

func (s source) webLookup(n *node) (webKey, webBinding, bool) {
	name := s.text(n)
	for p := webScope(n); p != nil; p = webScope(p.Parent()) {
		key := webKey{p.Id(), name}
		if b, ok := s.bindings.web.names[key]; ok {
			return key, b, true
		}
	}
	return webKey{}, webBinding{}, false
}

func (s source) webRole(n *node, depth int) string {
	if s.bindings == nil || s.bindings.web == nil || kind(n) != "identifier" || depth > 8 {
		return ""
	}
	_, b, ok := s.webLookup(n)
	if !ok {
		switch s.text(n) {
		case "expect", "require", "assert":
			return s.text(n)
		}
		return ""
	}
	if b.value == nil {
		return b.role
	}
	if b.value.EndByte() > n.StartByte() {
		return ""
	}
	if kind(b.value) == "call_expression" && s.text(field(b.value, "function")) == "require" && s.webRole(field(b.value, "function"), depth+1) == "require" {
		args := children(field(b.value, "arguments"))
		if len(args) == 1 && kind(args[0]) == "string" {
			switch trim(s.text(args[0])) {
			case "tape":
				return "tape"
			case "assert", "node:assert", "node:assert/strict":
				return "assert"
			}
		}
	}
	if kind(b.value) == "member_expression" && s.text(field(b.value, "property")) == "assert" {
		if obj := field(b.value, "object"); kind(obj) == "call_expression" && s.text(field(obj, "function")) == "require" && s.webRole(field(obj, "function"), depth+1) == "require" {
			args := children(field(obj, "arguments"))
			if len(args) == 1 && kind(args[0]) == "string" && trim(s.text(args[0])) == "chai" {
				return "assert"
			}
		}
	}
	return s.webRole(b.value, depth+1)
}
