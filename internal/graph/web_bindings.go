package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Web bindings are scoped to one parse. An empty declaration blocks an outer
// matcher, even if the local declaration appears after the use.
type webKey struct {
	scope uintptr
	name  string
}
type webBinding struct {
	role    string
	value   *node
	prop    string
	isClass bool
}
type webHook struct {
	kind        string
	at          Span
	body        *node
	conditional bool
}
type webFile struct {
	names map[webKey]webBinding
	hooks map[uintptr][]webHook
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

func webHookScope(call *node) (*node, bool) {
	conditional := false
	for p := call.Parent(); p != nil; p = p.Parent() {
		switch kind(p) {
		case "expression_statement", "parenthesized_expression":
			continue
		case "program":
			return p, conditional
		case "statement_block":
			switch kind(p.Parent()) {
			case "arrow_function", "function_expression", "function_declaration", "method_definition":
				return p, conditional
			default:
				conditional = true
			}
		default:
			conditional = true
		}
	}
	return nil, conditional
}

// webBindingIndex builds and queries lexical bindings for JS/TS/TSX modules.
type webBindingIndex struct {
	s source
}

func (wb webBindingIndex) index(root *node) {
	s := wb.s
	w := &webFile{names: map[webKey]webBinding{}, hooks: map[uintptr][]webHook{}}
	s.bindings.web = w
	var declare func(*node, *node, webBinding)
	declare = func(scope, n *node, b webBinding) {
		if n == nil || scope == nil {
			return
		}
		switch kind(n) {
		case "object_pattern":
			for _, part := range children(n) {
				if b.value != nil && b.prop == "" {
					switch kind(part) {
					case "shorthand_property_identifier_pattern":
						declare(scope, part, webBinding{value: b.value, prop: s.text(part)})
						continue
					case "pair_pattern":
						key, val := field(part, "key"), field(part, "value")
						if kind(key) == "property_identifier" && kind(val) == "identifier" {
							declare(scope, val, webBinding{value: b.value, prop: s.text(key)})
							continue
						}
					}
				}
				declare(scope, part, webBinding{})
			}
			return
		case "array_pattern":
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
					declare(root, local, webBinding{role: s.fw.Export(s.lang, fw.Import, mod, s.text(name))})
				case "identifier":
					if kind(c.Parent()) == "import_clause" || kind(c.Parent()) == "namespace_import" {
						role := s.fw.Export(s.lang, fw.Import, mod, "default")
						if kind(c.Parent()) == "import_clause" {
							w.tape = w.tape || role == "tape"
						}
						declare(root, c, webBinding{role: role})
					}
				}
				return true
			})
			return false
		case "variable_declarator":
			var b webBinding
			val := field(n, "value")
			if kind(n.Parent()) == "lexical_declaration" && s.text(n.Parent().Child(0)) == "const" {
				b.value = val
			} else if val != nil && (kind(val) == "call_expression" || kind(val) == "member_expression") {
				b.value = val
			}
			scope := webScope(n)
			if kind(n.Parent()) == "variable_declaration" {
				for scope != nil && kind(scope) != "program" && kind(scope) != "function_declaration" && kind(scope) != "function_expression" && kind(scope) != "arrow_function" {
					scope = webScope(scope.Parent())
				}
			}
			declare(scope, field(n, "name"), b)
		case "class_declaration":
			declare(webScope(n.Parent()), field(n, "name"), webBinding{isClass: true})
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
		case "interface_declaration", "type_alias_declaration":
			if name := field(n, "name"); name != nil {
				declare(webScope(n.Parent()), name, webBinding{})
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
	for _, lhs := range writes {
		if key, _, ok := wb.lookup(lhs); ok {
			w.names[key] = webBinding{}
		}
	}
	for _, call := range calls {
		fn := field(call, "function")
		if role := wb.role(fn, 0); role == "setup" || role == "teardown" {
			if scope, conditional := webHookScope(call); scope != nil {
				h := webHook{kind: role, at: s.span(call), conditional: conditional}
				if !conditional && !call.HasError() {
					if a := children(field(call, "arguments")); len(a) >= 1 && (kind(a[0]) == "arrow_function" || kind(a[0]) == "function_expression") {
						h.body = field(a[0], "body")
					}
				}
				if h.body == nil {
					h.conditional = true
				}
				w.hooks[scope.Id()] = append(w.hooks[scope.Id()], h)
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
		if wb.role(fn, 0) != "tape" {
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
		if key, _, ok := wb.lookup(lhs); ok {
			w.names[key] = webBinding{}
		}
	}
}

func (wb webBindingIndex) lookup(n *node) (webKey, webBinding, bool) {
	s := wb.s
	name := s.text(n)
	for p := webScope(n); p != nil; p = webScope(p.Parent()) {
		key := webKey{p.Id(), name}
		if b, ok := s.bindings.web.names[key]; ok {
			return key, b, true
		}
	}
	return webKey{}, webBinding{}, false
}

func (wb webBindingIndex) isBound(n *node, name string) bool {
	s := wb.s
	if s.bindings == nil || s.bindings.web == nil || n == nil || name == "" {
		return false
	}
	for p := webScope(n); p != nil; p = webScope(p.Parent()) {
		if _, ok := s.bindings.web.names[webKey{p.Id(), name}]; ok {
			return true
		}
	}
	return false
}
func (wb webBindingIndex) requireModule(n *node, depth int) (string, bool) {
	s := wb.s
	if kind(n) != "call_expression" || depth > 8 {
		return "", false
	}
	fn := field(n, "function")
	if s.text(fn) != "require" || wb.role(fn, depth+1) != "require" {
		return "", false
	}
	args := children(field(n, "arguments"))
	if len(args) != 1 || kind(args[0]) != "string" {
		return "", false
	}
	return trim(s.text(args[0])), true
}

func (wb webBindingIndex) role(n *node, depth int) string {
	s := wb.s
	if s.bindings == nil || s.bindings.web == nil || n == nil || depth > 8 {
		return ""
	}
	if kind(n) == "member_expression" {
		obj, prop := field(n, "object"), s.text(field(n, "property"))
		if mod, ok := wb.requireModule(obj, depth+1); ok {
			return s.fw.Export(s.lang, fw.Import, mod, prop)
		}
		if wb.role(obj, depth+1) == "chai" {
			return s.fw.Export(s.lang, fw.Import, "chai", prop)
		}
		return ""
	}
	if kind(n) != "identifier" {
		return ""
	}
	_, b, ok := wb.lookup(n)
	if !ok {
		// CommonJS require is a language construct, not a framework name.
		if s.text(n) == "require" {
			return "require"
		}
		return s.fw.Export(s.lang, fw.Global, s.text(n), s.text(n))
	}
	if b.value == nil {
		return b.role
	}
	if b.value.EndByte() > n.StartByte() {
		return ""
	}
	if b.prop != "" {
		if mod, ok := wb.requireModule(b.value, depth+1); ok {
			return s.fw.Export(s.lang, fw.Import, mod, b.prop)
		}
		if wb.role(b.value, depth+1) == "chai" {
			return s.fw.Export(s.lang, fw.Import, "chai", b.prop)
		}
		return ""
	}
	if mod, ok := wb.requireModule(b.value, depth+1); ok {
		if role := s.fw.Export(s.lang, fw.Import, mod, "default"); role != "" {
			return role
		}
	}
	return wb.role(b.value, depth+1)
}

func (wb webBindingIndex) suiteCall(call *node) bool {
	if call == nil || kind(call) != "call_expression" {
		return false
	}
	return wb.isSuiteCallee(field(call, "function"), 0)
}

func (wb webBindingIndex) isSuiteCallee(fn *node, depth int) bool {
	if fn == nil || depth > 4 {
		return false
	}
	if wb.role(fn, 0) == "suite" {
		return true
	}
	switch kind(fn) {
	case "member_expression":
		prop := strings.TrimSpace(wb.s.text(field(fn, "property")))
		switch prop {
		case "only", "skip", "concurrent", "sequential", "each", "todo", "shuffle":
			return wb.isSuiteCallee(field(fn, "object"), depth+1)
		}
	case "call_expression":
		return wb.isSuiteCallee(field(fn, "function"), depth+1)
	}
	return false
}
