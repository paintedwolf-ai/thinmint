package graph

import (
	"slices"
	"sort"
	"strings"
)

// lexical is one lexical scope. Closures bound where a local belongs to the
// declaration itself. An isolated closure sees only the names it lists.
type lexical struct {
	start, end, parent int
	closure, isolated  bool
	captures           map[string]bool
	names              map[string]int
}

// binding is a name in the scope that declares it, or -1 for storage outside
// every scope of the file, such as a module variable or a field.
type binding struct {
	scope int
	name  string
}

type nameRead struct {
	at    Span
	name  string
	scope int
	field bool
	// init is the assignment whose value contains the read, or -1.
	init int
}

// store is a declaration or assignment. The reads in source supply its value.
type store struct {
	name       string
	scope      int
	field      bool
	source     Span
	start      int
	resolvedTo binding
}

type guardedBody struct {
	statement, body Span
}

// useScan collects the reads, stores and scopes of one file in a single walk.
type useScan struct {
	source
	scopes []lexical
	reads  []nameRead
	stores []store
	guards []guardedBody
	byName map[binding][]int
	outer  map[binding]bool
	// calls counts the calls walked so far.
	calls int
}

func (u *useScan) functionScoped() bool {
	return u.lang == "py" || u.lang == "rb" || u.lang == "php"
}

func (u *useScan) push(n *node, closure bool, parent int) int {
	u.scopes = append(u.scopes, lexical{start: int(n.StartByte()), end: int(n.EndByte()), parent: parent, closure: closure, names: map[string]int{}})
	return len(u.scopes) - 1
}

func (u *useScan) declare(name string, scope, at int) {
	if u.functionScoped() {
		for scope >= 0 && !u.scopes[scope].closure {
			scope = u.scopes[scope].parent
		}
	}
	if u.lang == "rb" {
		// A Ruby block assigns an enclosing local when there is one.
		for s := scope; s >= 0; s = u.scopes[s].parent {
			if _, ok := u.scopes[s].names[name]; ok {
				return
			}
			if u.scopes[s].isolated {
				break
			}
		}
	}
	if scope < 0 {
		return
	}
	if _, ok := u.scopes[scope].names[name]; !ok {
		u.scopes[scope].names[name] = at
	}
}

func isNameNode(n *node) bool { return isNameKind(kind(n)) }

func isNameKind(k string) bool {
	switch k {
	case "identifier", "simple_identifier", "variable_name", "interpolated_identifier",
		"shorthand_property_identifier", "shorthand_property_identifier_pattern", "shorthand_field_identifier":
		return true
	}
	return false
}

func sameNode(a, b *node) bool { return a != nil && b != nil && a.Id() == b.Id() }

// memberLabel reports whether n names a member or an argument label. Neither
// refers to a local of the same spelling. The walk passes the parent down,
// because finding it from the node searches the tree from its root.
func memberLabel(p, n *node) bool {
	switch kind(p) {
	case "attribute":
		return sameNode(field(p, "attribute"), n)
	case "keyword_argument", "method_invocation", "member_access_expression", "member_call_expression", "nullsafe_member_call_expression", "named_expression_label":
		return sameNode(field(p, "name"), n)
	case "field_access":
		return sameNode(field(p, "field"), n)
	case "call":
		return sameNode(field(p, "method"), n)
	case "navigation_expression":
		return p.NamedChildCount() > 1 && sameNode(p.NamedChild(p.NamedChildCount()-1), n)
	case "navigation_suffix", "value_argument_label", "name_colon", "scoped_identifier":
		return true
	}
	return false
}

func (u *useScan) spelling(n *node) string {
	name := u.text(n)
	if kind(n) == "interpolated_identifier" && len(name) > 1 && name[0] == '$' {
		name = name[1:]
	}
	if u.lang == "kt" {
		name = kotlinUnwrapName(name)
	}
	return name
}

// ownField returns the field name of a member of the enclosing instance. The
// name is storage that outlives the declaration.
func (u *useScan) ownField(n *node) string {
	switch kind(n) {
	case "instance_variable":
		if name := u.text(n); len(name) > 1 {
			return name[1:]
		}
		return ""
	case "attribute", "member_expression", "field_expression", "field_access", "navigation_expression", "member_access_expression":
	default:
		return ""
	}
	if n.ChildCount() < 2 {
		return ""
	}
	last := n.Child(n.ChildCount() - 1)
	if kind(last) == "navigation_suffix" && last.NamedChildCount() == 1 {
		last = last.NamedChild(0)
	}
	switch u.text(n.Child(0)) {
	case "self", "this", "$this":
		return u.text(last)
	}
	return ""
}

func (u *useScan) read(n *node, scope int) {
	u.reads = append(u.reads, nameRead{at: u.span(n), name: u.spelling(n), scope: scope, init: -1})
}

func isLoop(k string) bool {
	switch k {
	case "range_clause", "for_in_clause", "for_in_statement", "for_statement", "for_range_loop", "enhanced_for_statement", "foreach_statement", "for_expression", "for":
		return true
	}
	return false
}

func isAssignment(k string) bool {
	switch k {
	case "assignment", "augmented_assignment", "assignment_expression", "augmented_assignment_expression", "assignment_statement", "operator_assignment", "compound_assignment_expr",
		"short_var_declaration", "variable_declarator", "let_declaration", "const_item", "var_spec", "const_spec", "init_declarator", "named_expression", "let_condition",
		"property_declaration", "as_pattern":
		return true
	}
	return false
}

func isCall(k string) bool {
	switch k {
	case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression",
		"new_expression", "object_creation_expression", "macro_invocation", "yield", "yield_expression":
		return true
	}
	return false
}

func (u *useScan) targets(n *node) (left, right *node, declares, ok bool) {
	if isLoop(kind(n)) && u.lang != "go" && u.adapter.loopParts != nil {
		left, right = u.adapter.loopParts(&builder{source: u.source}, n)
		return left, right, true, left != nil
	}
	switch kind(n) {
	case "assignment", "augmented_assignment", "assignment_expression", "augmented_assignment_expression", "assignment_statement", "operator_assignment", "compound_assignment_expr":
		left, right = field(n, "left"), field(n, "right")
		if left == nil {
			left, right = field(n, "target"), field(n, "result")
		}
		if left == nil && n.NamedChildCount() > 1 {
			left, right = n.NamedChild(0), n.NamedChild(n.NamedChildCount()-1)
		}
		declares = u.functionScoped()
	case "short_var_declaration", "range_clause", "for_in_clause", "for_in_statement", "for_statement", "for_range_loop", "enhanced_for_statement", "foreach_statement", "for_expression", "for":
		left, right = field(n, "left"), field(n, "right")
		if left == nil {
			left, right = field(n, "pattern"), field(n, "value")
		}
		if left == nil {
			left = field(n, "name")
		}
		if left == nil {
			left, right = field(n, "declarator"), field(n, "right")
		}
		if left == nil {
			left, right = field(n, "item"), field(n, "collection")
		}
		declares = true
	case "variable_declarator", "let_declaration", "const_item", "var_spec", "const_spec", "init_declarator", "named_expression", "let_condition":
		for _, key := range []string{"name", "pattern", "declarator"} {
			if left == nil {
				left = field(n, key)
			}
		}
		right = field(n, "value")
		if right == nil && kind(n) == "variable_declarator" && n.NamedChildCount() > 1 {
			right = n.NamedChild(n.NamedChildCount() - 1)
		}
		declares = true
	case "property_declaration":
		for _, c := range children(n) {
			switch {
			case kind(c) == "modifiers" || kind(c) == "value_binding_pattern":
			case left == nil:
				left = c
			default:
				right = c
			}
		}
		declares = true
	case "as_pattern":
		if n.NamedChildCount() > 1 {
			left, right = n.NamedChild(n.NamedChildCount()-1), n.NamedChild(0)
		}
		declares = true
	}
	return left, right, declares, left != nil
}

// bindTarget records the names a pattern assigns. A member or element target
// changes the object at its root, so the root may hold the stored value.
func (u *useScan) bindTarget(parent, n *node, scope int, declares bool, value store) {
	if n == nil {
		return
	}
	if name := u.ownField(n); name != "" {
		value.name, value.scope, value.field = name, -1, true
		u.stores = append(u.stores, value)
		return
	}
	if isNameNode(n) && !memberLabel(parent, n) {
		value.name, value.scope = u.spelling(n), scope
		if declares {
			u.declare(value.name, scope, value.start)
		}
		u.stores = append(u.stores, value)
		return
	}
	switch kind(n) {
	case "attribute", "member_expression", "selector_expression", "field_expression", "field_access", "member_access_expression", "navigation_expression",
		"subscript", "subscript_expression", "index_expression", "element_access_expression", "array_access", "element_reference":
		for root := n; root != nil && root.NamedChildCount() > 0; {
			parent, root = root, root.NamedChild(0)
			if name := u.ownField(root); name != "" || isNameNode(root) {
				u.bindTarget(parent, root, scope, false, value)
				break
			}
		}
		return
	}
	if d := field(n, "default"); d != nil {
		u.walk(n, d, scope)
	}
	for _, c := range children(n) {
		switch kind(c) {
		case "type", "type_annotation", "type_identifier", "user_type", "property_identifier":
			continue
		}
		u.bindTarget(n, c, scope, declares, value)
	}
}

func (u *useScan) assignment(n *node, k string, scope int) bool {
	if !isAssignment(k) && !isLoop(k) {
		return false
	}
	left, right, declares, ok := u.targets(n)
	if !ok {
		return false
	}
	value := store{source: u.span(right), start: int(n.EndByte())}
	if isLoop(kind(n)) {
		value.start = int(left.StartByte())
	}
	lo, calls, first := len(u.reads), u.calls, len(u.stores)
	if right != nil {
		u.walk(n, right, scope)
	}
	hi := len(u.reads)
	if hi == lo && u.calls == calls {
		// Nothing in the value refers to another value.
		value.source = Span{}
	}
	u.bindTarget(n, left, scope, declares, value)
	if len(u.stores) > first {
		for i := lo; i < hi; i++ {
			if u.reads[i].init < 0 {
				u.reads[i].init = len(u.stores) - 1
			}
		}
	}
	for _, c := range children(n) {
		if sameNode(c, right) {
			continue
		}
		if sameNode(c, left) && !u.targetReads(n, left) {
			continue
		}
		u.walk(n, c, scope)
	}
	return true
}

// targetReads reports whether assigning to left also reads it.
func (u *useScan) targetReads(n, left *node) bool {
	switch kind(n) {
	case "augmented_assignment", "augmented_assignment_expression", "operator_assignment", "compound_assignment_expr":
		return true
	case "assignment_statement", "assignment_expression", "assignment":
		if op := u.text(field(n, "operator")); op != "" && op != "=" {
			return true
		}
		return !isNameNode(left) && u.ownField(left) == "" && !isTargetPattern(left)
	}
	return false
}

func isTargetPattern(n *node) bool {
	switch kind(n) {
	case "pattern_list", "tuple_pattern", "list_pattern", "array_pattern", "object_pattern", "expression_list", "tuple", "left_assignment_list", "directly_assignable_expression":
		return !slices.ContainsFunc(children(n), func(c *node) bool { return !isNameNode(c) })
	}
	return false
}

func isBlockScope(k string) bool {
	switch k {
	case "block", "statement_block", "compound_statement", "statements", "control_structure_body",
		"if_statement", "if_expression", "for_statement", "for_in_statement", "for_range_loop", "enhanced_for_statement", "foreach_statement", "for_expression",
		"expression_switch_statement", "type_switch_statement", "switch_statement", "match_arm", "catch_clause", "catch_block":
		return true
	}
	return false
}

func (u *useScan) closureKind(k string) bool {
	switch k {
	case "func_literal", "arrow_function", "function_expression", "lambda", "lambda_literal", "closure_expression",
		"lambda_expression", "anonymous_method_expression", "anonymous_function", "do_block", "function_definition", "function_declaration",
		"function_item", "method_declaration", "method_definition", "method", "singleton_method", "constructor_declaration",
		"anonymous_function_creation_expression", "generator_function", "local_function_statement":
		return true
	case "block":
		return u.lang == "rb"
	}
	return false
}

func (u *useScan) walk(parent, n *node, scope int) {
	if n == nil {
		return
	}
	k := kind(n)
	if isNameKind(k) {
		if !memberLabel(parent, n) {
			u.read(n, scope)
		}
		return
	}
	if isCall(k) {
		u.calls++
	}
	switch {
	case u.closureKind(k):
		scope = u.push(n, true, scope)
		inner := &u.scopes[scope]
		if u.lang == "php" && k != "arrow_function" || k == "method" {
			inner.isolated = true
			inner.captures = map[string]bool{}
			for _, c := range children(n) {
				if kind(c) == "anonymous_function_use_clause" {
					traverse(c, func(v *node) bool {
						if kind(v) == "variable_name" {
							inner.captures[u.text(v)] = true
						}
						return true
					})
				}
			}
		}
		u.parameters(n, scope)
	case !u.functionScoped() && isBlockScope(k):
		scope = u.push(n, false, scope)
	}
	if k == "if_statement" {
		if body := field(n, "consequence"); body != nil {
			u.guards = append(u.guards, guardedBody{u.span(n), u.span(body)})
		}
	}
	if k == "global_statement" || k == "nonlocal_statement" {
		u.shareNames(n, scope)
		return
	}
	if k == "assert_statement" && n.NamedChildCount() > 1 && u.lang == "py" {
		// The message is evaluated only after the check has failed.
		u.walk(n, n.NamedChild(0), scope)
		return
	}
	if u.assignment(n, k, scope) {
		return
	}
	if name := u.ownField(n); name != "" {
		u.reads = append(u.reads, nameRead{at: u.span(n), name: name, scope: -1, field: true, init: -1})
		return
	}
	if u.lang == "kt" && (k == "string_literal" || k == "multiline_string_literal") {
		u.kotlinTemplate(n, scope)
	}
	if strings.Contains(k, "parameter") && k != "parameterized_type" {
		// A closure declares its own parameters.
		return
	}
	for i := range n.NamedChildCount() {
		u.walk(n, n.NamedChild(i), scope)
	}
}

// kotlinTemplate reads "$name" references. The grammar can return them as
// plain string content. An escaped dollar sign is a separate node.
func (u *useScan) kotlinTemplate(n *node, scope int) {
	for _, c := range children(n) {
		if kind(c) != "string_content" {
			continue
		}
		at := u.span(c)
		for i := at.Start; i < at.End; i++ {
			if u.data[i] != '$' {
				continue
			}
			end := i + 1
			for end < int(n.EndByte()) && isWordByte(u.data[end]) {
				end++
			}
			if end > i+1 && (u.data[i+1] < '0' || u.data[i+1] > '9') {
				read := Span{Path: at.Path, Line: at.Line, Column: at.Column + i + 1 - at.Start, Start: i + 1, End: end}
				u.reads = append(u.reads, nameRead{at: read, name: string(u.data[i+1 : end]), scope: scope, init: -1})
			}
		}
	}
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// parameters declares the parameters of a closure in its own scope. A default
// value is evaluated outside it.
func (u *useScan) parameters(n *node, scope int) {
	var visit func(*node)
	visit = func(c *node) {
		if isNameNode(c) {
			u.scopes[scope].names[u.spelling(c)] = int(n.StartByte())
			return
		}
		value := firstNode(field(c, "value"), field(c, "default_value"), field(c, "right"))
		for _, x := range children(c) {
			if sameNode(x, value) {
				u.walk(c, x, u.scopes[scope].parent)
				continue
			}
			visit(x)
		}
	}
	single := field(n, "parameter")
	for _, c := range children(n) {
		if strings.Contains(kind(c), "parameter") || sameNode(c, single) {
			visit(c)
		}
	}
	if d := field(n, "declarator"); d != nil {
		traverse(d, func(c *node) bool {
			if kind(c) == "parameter_list" {
				visit(c)
				return false
			}
			return true
		})
	}
}

// shareNames marks names that a Python function assigns in an outer scope.
func (u *useScan) shareNames(n *node, scope int) {
	for scope >= 0 && !u.scopes[scope].closure {
		scope = u.scopes[scope].parent
	}
	if scope < 0 {
		return
	}
	if u.outer == nil {
		u.outer = map[binding]bool{}
	}
	for _, c := range children(n) {
		if isNameNode(c) {
			u.outer[binding{scope, u.text(c)}] = true
		}
	}
}

func (u *useScan) enclosingClosure(scope int) int {
	for scope >= 0 && !u.scopes[scope].closure {
		scope = u.scopes[scope].parent
	}
	return scope
}

// resolve finds the declaration a name refers to at one position.
func (u *useScan) resolve(name string, scope, at int, field bool) binding {
	if field {
		return binding{-1, name}
	}
	from := u.enclosingClosure(scope)
	for s := scope; s >= 0; s = u.scopes[s].parent {
		if u.outer[binding{s, name}] {
			continue
		}
		if start, ok := u.scopes[s].names[name]; ok && (u.functionScoped() || at >= start || u.enclosingClosure(s) != from) {
			return binding{s, name}
		}
		if u.scopes[s].isolated && !u.scopes[s].captures[name] && u.scopes[s].parent >= 0 {
			if u.lang == "php" {
				return binding{s, name}
			}
		}
	}
	return binding{-1, name}
}

func (u *useScan) resolveAll() {
	sort.SliceStable(u.reads, func(i, j int) bool { return u.reads[i].at.Start < u.reads[j].at.Start })
	u.byName = map[binding][]int{}
	for i := range u.stores {
		s := &u.stores[i]
		s.resolvedTo = u.resolve(s.name, s.scope, s.start, s.field)
		u.byName[s.resolvedTo] = append(u.byName[s.resolvedTo], i)
	}
}

func (u *useScan) bindingOf(r nameRead) binding {
	return u.resolve(r.name, r.scope, r.at.Start, r.field)
}
