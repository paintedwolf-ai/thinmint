package graph

import (
	"slices"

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

const (
	maxWebIndexNodes   = 200000
	maxWebAncestorWalk = 256
)

type webFile struct {
	names     map[webKey]webBinding
	hooks     map[uintptr][]webHook
	scopes    map[uintptr]*node
	nodeScope map[uintptr]*node
	roles     map[uintptr]string
	tape      bool
	exhausted bool
}

func isWebScopeKind(k string) bool {
	switch k {
	case "program", "statement_block", "arrow_function", "function_expression", "function_declaration", "catch_clause", "for_in_statement", "for_statement":
		return true
	}
	return false
}

func webScope(n *node) *node {
	for steps := 0; n != nil && steps < maxWebAncestorWalk; n, steps = n.Parent(), steps+1 {
		if isWebScopeKind(kind(n)) {
			return n
		}
	}
	return nil
}

func webHookScope(call *node) (*node, bool) {
	conditional := false
	for p, steps := call.Parent(), 0; p != nil && steps < maxWebAncestorWalk; p, steps = p.Parent(), steps+1 {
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
	w := &webFile{
		names:     map[webKey]webBinding{},
		hooks:     map[uintptr][]webHook{},
		scopes:    map[uintptr]*node{},
		nodeScope: map[uintptr]*node{},
		roles:     map[uintptr]string{},
	}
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
	// All bindings are indexed in a single iterative top-down pass that tracks
	// the enclosing scope directly, avoiding repeated ancestor walks and deep recursion.
	type scopedNode struct {
		n     *node
		scope *node
	}
	var writes, calls []scopedNode
	stack := []scopedNode{{n: root, scope: nil}}
	visited := 0
	for len(stack) > 0 {
		if visited >= maxWebIndexNodes {
			w.exhausted = true
			return
		}
		visited++
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n, parentScope := cur.n, cur.scope
		if n == nil {
			continue
		}
		curScope := parentScope
		if isWebScopeKind(kind(n)) {
			w.scopes[n.Id()] = parentScope
			curScope = n
		}
		descend := true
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
						if role == "" && kind(c.Parent()) == "import_clause" && (mod == "node:process" || mod == "process") {
							role = "node-process"
						}
						if kind(c.Parent()) == "import_clause" {
							w.tape = w.tape || role == "tape"
						}
						declare(root, c, webBinding{role: role})
					}
				}
				return true
			})
			descend = false
		case "variable_declarator":
			var b webBinding
			val := field(n, "value")
			if kind(n.Parent()) == "lexical_declaration" && s.text(n.Parent().Child(0)) == "const" {
				b.value = val
			} else if val != nil && (kind(val) == "call_expression" || kind(val) == "member_expression") {
				b.value = val
			}
			scope := curScope
			if kind(n.Parent()) == "variable_declaration" {
				for scope != nil && kind(scope) != "program" && kind(scope) != "function_declaration" && kind(scope) != "function_expression" && kind(scope) != "arrow_function" {
					scope = w.scopes[scope.Id()]
				}
			}
			declare(scope, field(n, "name"), b)
		case "class_declaration":
			declare(curScope, field(n, "name"), webBinding{isClass: true})
		case "function_declaration", "function_expression", "arrow_function", "catch_clause":
			if name := field(n, "name"); name != nil {
				scope := n
				if kind(n) == "function_declaration" {
					scope = parentScope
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
				declare(curScope, name, webBinding{})
			}
		case "assignment_expression", "augmented_assignment_expression", "update_expression":
			if lhs := n.NamedChild(0); kind(lhs) == "identifier" {
				writes = append(writes, scopedNode{n: lhs, scope: curScope})
			}
		case "for_in_statement":
			declare(n, field(n, "left"), webBinding{})
		case "call_expression":
			if fn := field(n, "function"); kind(fn) == "identifier" {
				w.nodeScope[fn.Id()] = curScope
				calls = append(calls, scopedNode{n: n, scope: curScope})
			}
		}
		if descend {
			c := n.NamedChildCount()
			for i := int(c) - 1; i >= 0; i-- {
				stack = append(stack, scopedNode{n: n.NamedChild(uint(i)), scope: curScope})
			}
		}
	}
	for _, lhs := range writes {
		if key, _, ok := wb.lookupAt(lhs.n, lhs.scope); ok {
			w.names[key] = webBinding{}
		}
	}
	for _, entry := range calls {
		call := entry.n
		fn := field(call, "function")
		role := wb.roleAt(fn, entry.scope, 0)
		if role == "setup" || role == "teardown" {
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
			continue
		}
		if role != "tape" {
			continue
		}
		args := field(call, "arguments")
		if args == nil || args.NamedChildCount() < 2 {
			continue
		}
		cb := args.NamedChild(args.NamedChildCount() - 1)
		if kind(cb) != "arrow_function" && kind(cb) != "function_expression" {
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
		if key, _, ok := wb.lookupAt(lhs.n, lhs.scope); ok {
			w.names[key] = webBinding{}
		}
	}
	// Clear any roles cached before tape-handle registration and final write invalidation.
	clear(w.roles)
}

func (wb webBindingIndex) nextScope(p *node) *node {
	if p == nil {
		return nil
	}
	if w := wb.s.bindings.web; w != nil {
		if parent, ok := w.scopes[p.Id()]; ok {
			return parent
		}
	}
	return webScope(p.Parent())
}

func (wb webBindingIndex) lookupAt(n, startScope *node) (webKey, webBinding, bool) {
	s := wb.s
	if s.bindings == nil || s.bindings.web == nil || n == nil {
		return webKey{}, webBinding{}, false
	}
	name := s.text(n)
	for p, steps := startScope, 0; p != nil && steps < maxWebAncestorWalk; p, steps = wb.nextScope(p), steps+1 {
		key := webKey{p.Id(), name}
		if b, ok := s.bindings.web.names[key]; ok {
			return key, b, true
		}
	}
	return webKey{}, webBinding{}, false
}

func (wb webBindingIndex) lookup(n *node) (webKey, webBinding, bool) {
	if n != nil && wb.s.bindings != nil && wb.s.bindings.web != nil {
		if sc, ok := wb.s.bindings.web.nodeScope[n.Id()]; ok {
			return wb.lookupAt(n, sc)
		}
	}
	return wb.lookupAt(n, webScope(n))
}

func (wb webBindingIndex) isBound(n *node, name string) bool {
	s := wb.s
	if s.bindings == nil || s.bindings.web == nil || n == nil || name == "" {
		return false
	}
	for p, steps := webScope(n), 0; p != nil && steps < maxWebAncestorWalk; p, steps = wb.nextScope(p), steps+1 {
		if _, ok := s.bindings.web.names[webKey{p.Id(), name}]; ok {
			return true
		}
	}
	return false
}
func (wb webBindingIndex) isShadowedInEnclosingBlock(n *node, name, allowedRole string) bool {
	s := wb.s
	if s.bindings == nil || s.bindings.web == nil || n == nil || name == "" {
		return false
	}
	for p, steps := webScope(n), 0; p != nil && steps < maxWebAncestorWalk; p, steps = wb.nextScope(p), steps+1 {
		if kind(p) == "program" {
			break
		}
		if b, ok := s.bindings.web.names[webKey{p.Id(), name}]; ok {
			return allowedRole == "" || b.role != allowedRole
		}
	}
	return false
}

// webSuiteCallInfo describes a parsed JS/TS suite registration call.
type webSuiteCallInfo struct {
	Label   string
	Skipped bool
}

func webStaticSuiteLabel(s source, n *node) string {
	switch kind(n) {
	case "string":
		return trim(s.text(n))
	case "template_string":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if kind(n.NamedChild(i)) == "template_substitution" {
				return ""
			}
		}
		return trim(s.text(n))
	}
	return ""
}

func (wb webBindingIndex) callRoleAndMods(call *node, baseRole, skipRole string) (string, []string, bool) {
	s := wb.s
	if kind(call) != "call_expression" {
		return "", nil, false
	}
	callee := field(call, "function")
	if kind(callee) == "call_expression" {
		inner := field(callee, "function")
		if kind(inner) != "member_expression" {
			return "", nil, false
		}
		mod := s.text(field(inner, "property"))
		if mod != "each" && mod != "for" {
			return "", nil, false
		}
		callee = field(inner, "object")
	}
	if callee == nil {
		return "", nil, false
	}
	var role string
	var mods []string
	cur := callee
	for depth := 0; cur != nil && depth < 8; depth++ {
		if r := wb.role(cur, 0); r == baseRole || r == skipRole {
			role = r
			break
		}
		if kind(cur) != "member_expression" {
			break
		}
		prop := field(cur, "property")
		if prop == nil {
			break
		}
		mod := s.text(prop)
		switch mod {
		case "skip", "todo", "fixme", "only", "concurrent", "sequential", "serial", "shuffle", "fails":
			mods = append(mods, mod)
		default:
			return "", nil, false
		}
		cur = field(cur, "object")
	}
	if role == "" {
		return "", nil, false
	}
	return role, mods, true
}

func webHasSkipModifier(mods []string) bool {
	for _, mod := range mods {
		if mod == "skip" || mod == "todo" || mod == "fixme" {
			return true
		}
	}
	return false
}

func (wb webBindingIndex) suiteCallInfo(call *node) (webSuiteCallInfo, bool) {
	s := wb.s
	role, mods, ok := wb.callRoleAndMods(call, "suite", "suite_skip")
	if !ok {
		return webSuiteCallInfo{}, false
	}
	args := field(call, "arguments")
	if args == nil || args.NamedChildCount() < 2 {
		return webSuiteCallInfo{}, false
	}
	hasCallback := false
	for i := uint(1); i < args.NamedChildCount(); i++ {
		switch kind(args.NamedChild(i)) {
		case "arrow_function", "function_expression":
			hasCallback = true
		}
	}
	if !hasCallback {
		return webSuiteCallInfo{}, false
	}
	return webSuiteCallInfo{
		Label:   webStaticSuiteLabel(s, args.NamedChild(0)),
		Skipped: role == "suite_skip" || webHasSkipModifier(mods),
	}, true
}

func webTestCallSkipped(s source, call *node) bool {
	if call == nil || s.bindings == nil || s.bindings.web == nil || s.bindings.web.exhausted {
		return false
	}
	role, mods, ok := (webBindingIndex{s}).callRoleAndMods(call, "test", "test_skip")
	if !ok {
		return false
	}
	return role == "test_skip" || webHasSkipModifier(mods)
}

func (wb webBindingIndex) enclosingSuites(n *node) ([]webSuiteCallInfo, bool) {
	s := wb.s
	if n == nil || s.bindings == nil || s.bindings.web == nil {
		return nil, false
	}
	if s.bindings.web.exhausted {
		return nil, true
	}
	var suites []webSuiteCallInfo
	exhausted := false
	for p, steps := n.Parent(), 0; p != nil; p, steps = p.Parent(), steps+1 {
		if steps >= maxWebAncestorWalk {
			exhausted = true
			break
		}
		if kind(p) != "call_expression" {
			continue
		}
		if info, ok := wb.suiteCallInfo(p); ok {
			suites = append(suites, info)
		} else if args := field(p, "arguments"); args != nil && args.StartByte() <= n.StartByte() && n.EndByte() <= args.EndByte() {
			// A callback of an unmodeled call is not at the top level.
			suites = append(suites, webSuiteCallInfo{})
		}
	}
	slices.Reverse(suites)
	return suites, exhausted
}

func webEnclosingSuites(s source, n *node) ([]webSuiteCallInfo, bool) {
	return (webBindingIndex{s}).enclosingSuites(n)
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
	return wb.roleAt(n, nil, depth)
}

func (wb webBindingIndex) roleAt(n, startScope *node, depth int) string {
	s := wb.s
	if s.bindings == nil || s.bindings.web == nil || n == nil || depth > 8 || s.bindings.web.exhausted {
		return ""
	}
	w := s.bindings.web
	if depth == 0 {
		if cached, ok := w.roles[n.Id()]; ok {
			return cached
		}
	}
	res := wb.computeRole(n, startScope, depth)
	if depth == 0 {
		w.roles[n.Id()] = res
	}
	return res
}

func (wb webBindingIndex) computeRole(n, startScope *node, depth int) string {
	s := wb.s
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
	var (
		b  webBinding
		ok bool
	)
	if startScope != nil {
		_, b, ok = wb.lookupAt(n, startScope)
	} else {
		_, b, ok = wb.lookup(n)
	}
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
