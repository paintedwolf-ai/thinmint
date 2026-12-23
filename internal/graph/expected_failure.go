package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type rootFailureStatus uint8

const (
	rootFailureFalse rootFailureStatus = iota
	rootFailureTrue
	rootFailureUnknown
)

func isKnownNarrowJSBuiltinError(name string) bool {
	switch name {
	case "AggregateError", "EvalError", "RangeError", "ReferenceError", "SyntaxError", "TypeError", "URIError":
		return true
	}
	return false
}

// pythonExpectedFailure resolves Python expected-failure manager contracts
// (root exception types, keyword filters, and AssertionError exclusion) using
// positive lexical and import bindings.
type pythonExpectedFailure struct {
	b *builder
}

// pythonBuiltinIdentity resolves an exception type AST node to a positive
// Python builtin name when provable from lexical and import bindings (no
// qualification stripping). It returns isLocalClass=true when the name binds
// to a class defined in the current file (not a builtin).
func (p pythonExpectedFailure) pythonBuiltinIdentity(arg *node) (builtin string, isLocalClass bool, ok bool) {
	b := p.b
	if arg == nil {
		return "", false, false
	}
	switch kind(arg) {
	case "identifier":
		name := b.text(arg)
		if b.shadow[name] || b.pyAssigned[name] {
			return "", false, false
		}
		if b.pyClasses != nil && b.pyClasses.byName[name] != nil {
			return "", true, false
		}
		if target, bound := b.pyImports[name]; bound {
			if bname, cut := strings.CutPrefix(target, "builtins."); cut {
				return bname, false, true
			}
			return "", false, false
		}
		return name, false, true
	case "attribute":
		obj := field(arg, "object")
		attr := b.text(field(arg, "attribute"))
		if kind(obj) == "identifier" {
			objName := b.text(obj)
			if !b.shadow[objName] && !b.pyAssigned[objName] {
				if target, bound := b.pyImports[objName]; bound && target == "builtins" {
					return attr, false, true
				}
			}
		}
		return "", false, false
	default:
		return "", false, false
	}
}

// pythonRootFailureArg classifies a Python exception argument using positive
// binding evidence (no qualification stripping).
func (p pythonExpectedFailure) pythonRootFailureArg(entry fw.Entry, arg *node) rootFailureStatus {
	if arg == nil || len(entry.RootTypes) == 0 {
		return rootFailureFalse
	}
	if kind(arg) == "tuple" {
		status := rootFailureFalse
		for _, item := range children(arg) {
			switch p.pythonRootFailureArg(entry, item) {
			case rootFailureTrue:
				return rootFailureTrue
			case rootFailureUnknown:
				status = rootFailureUnknown
			}
		}
		return status
	}
	builtin, isLocalClass, ok := p.pythonBuiltinIdentity(arg)
	if isLocalClass {
		return rootFailureFalse
	}
	if !ok {
		return rootFailureUnknown
	}
	if slices.Contains(entry.RootTypes, builtin) {
		return rootFailureTrue
	}
	if isKnownNarrowPythonBuiltin(builtin) {
		return rootFailureFalse
	}
	return rootFailureUnknown
}

// pythonArgExcludesAssertionError reports whether arg positively resolves to
// known Python builtin exception type(s) that cannot catch AssertionError.
func (p pythonExpectedFailure) pythonArgExcludesAssertionError(arg *node) bool {
	if arg == nil {
		return false
	}
	if kind(arg) == "tuple" {
		items := children(arg)
		if len(items) == 0 {
			return false
		}
		for _, item := range items {
			if !p.pythonArgExcludesAssertionError(item) {
				return false
			}
		}
		return true
	}
	builtin, _, ok := p.pythonBuiltinIdentity(arg)
	return ok && builtin != "AssertionError" && isKnownNarrowPythonBuiltin(builtin)
}

// pythonExpectedFailureArgs extracts the exception-type argument and keyword
// constraint flags from a bound Python expected-failure manager call.
func (p pythonExpectedFailure) pythonExpectedFailureArgs(mgr *node) (excNode *node, hasFilterKw, hasUnknownKw, hasSplat bool) {
	b := p.b
	for _, arg := range children(field(mgr, "arguments")) {
		switch kind(arg) {
		case "list_splat", "dictionary_splat":
			return nil, false, false, true
		case "keyword_argument":
			switch b.text(field(arg, "name")) {
			case "match", "expected_regex":
				hasFilterKw = true
			case "expected_exception", "expected_warning":
				if excNode == nil {
					excNode = field(arg, "value")
				}
			default:
				hasUnknownKw = true
			}
		default:
			if excNode == nil {
				excNode = arg
			}
		}
	}
	return excNode, hasFilterKw, hasUnknownKw, false
}

// pythonExpectedFailureTypes extracts canonical builtin failure identities
// ("py:builtin:<Name>") from a bound Python expected-failure manager call.
// Returns nil when keyword filters (such as match=), splats, local classes,
// or unresolved types are present.
func (p pythonExpectedFailure) pythonExpectedFailureTypes(mgr *node) []string {
	excNode, hasFilterKw, hasUnknownKw, hasSplat := p.pythonExpectedFailureArgs(mgr)
	if hasFilterKw || hasUnknownKw || hasSplat || excNode == nil {
		return nil
	}
	var collect func(*node) ([]string, bool)
	collect = func(arg *node) ([]string, bool) {
		if arg == nil {
			return nil, false
		}
		if kind(arg) == "tuple" {
			items := children(arg)
			if len(items) == 0 {
				return nil, false
			}
			var out []string
			for _, item := range items {
				sub, ok := collect(item)
				if !ok {
					return nil, false
				}
				out = append(out, sub...)
			}
			return out, true
		}
		builtin, isLocalClass, ok := p.pythonBuiltinIdentity(arg)
		if ok && !isLocalClass && isKnownNarrowPythonBuiltin(builtin) {
			return []string{"py:builtin:" + builtin}, true
		}
		return nil, false
	}
	types, ok := collect(excNode)
	if !ok {
		return nil
	}
	return types
}

// pythonExpectedFailureContract returns the check variant and canonical narrow
// expected-failure identities for a Python expected-failure manager.
func (p pythonExpectedFailure) pythonExpectedFailureContract(mgr *node) (string, []string) {
	if entry, ok := p.pythonExpectedFailureEntry(mgr); ok && entry.Variant == "warning" {
		return "warning", nil
	}
	switch p.pythonExpectedFailureStatus(mgr) {
	case rootFailureTrue:
		return "root_failure", nil
	case rootFailureUnknown:
		return "unknown_failure", nil
	}
	return "", p.pythonExpectedFailureTypes(mgr)
}

// webExpectedFailure classifies JS/TS toThrow matcher arguments using lexical bindings.
type webExpectedFailure struct {
	s source
}

// webRootFailureArg classifies a JS/TS toThrow matcher argument using lexical
// bindings (no qualification stripping).
func (w webExpectedFailure) webRootFailureArg(entry fw.Entry, arg *node) rootFailureStatus {
	s := w.s
	if arg == nil || len(entry.RootTypes) == 0 {
		return rootFailureFalse
	}
	switch kind(arg) {
	case "string", "template_string", "regex", "new_expression":
		return rootFailureFalse
	case "identifier":
		name := s.text(arg)
		if s.bindings != nil && s.bindings.web != nil {
			if _, binding, bound := (webBindingIndex{s}).lookup(arg); bound {
				if binding.isClass {
					return rootFailureFalse
				}
				return rootFailureUnknown
			}
		}
		if slices.Contains(entry.RootTypes, name) {
			return rootFailureTrue
		}
		if isKnownNarrowJSBuiltinError(name) {
			return rootFailureFalse
		}
		return rootFailureUnknown
	case "member_expression":
		obj := field(arg, "object")
		prop := s.text(field(arg, "property"))
		if kind(obj) == "identifier" && s.text(obj) == "globalThis" {
			shadowed := false
			if s.bindings != nil && s.bindings.web != nil {
				_, _, shadowed = (webBindingIndex{s}).lookup(obj)
			}
			if !shadowed {
				if slices.Contains(entry.RootTypes, prop) {
					return rootFailureTrue
				}
				if isKnownNarrowJSBuiltinError(prop) {
					return rootFailureFalse
				}
			}
		}
		return rootFailureUnknown
	default:
		return rootFailureUnknown
	}
}

func (p pythonExpectedFailure) pythonExpectedFailureEntry(mgr *node) (fw.Entry, bool) {
	b := p.b
	if kind(mgr) != "call" {
		return fw.Entry{}, false
	}
	fn := b.text(field(mgr, "function"))
	if fn == "" {
		return fw.Entry{}, false
	}
	if e, ok := b.pythonImportEntry(fn); ok {
		return e, true
	}
	if base, method, ok := strings.Cut(fn, "."); ok && base == "self" && !b.pyAssigned["self"] {
		if t, _, bound := b.fw.Bound("py", fw.Receiver, "self"); bound {
			if e, listed := t.Names[method]; listed {
				return e, true
			}
		}
	}
	return fw.Entry{}, false
}

func (p pythonExpectedFailure) pythonExpectedFailureStatus(mgr *node) rootFailureStatus {
	entry, ok := p.pythonExpectedFailureEntry(mgr)
	if !ok || contextEffect(entry) != fw.ExpectedFailure || len(entry.RootTypes) == 0 {
		return rootFailureFalse
	}
	excNode, hasFilterKw, hasUnknownKw, hasSplat := p.pythonExpectedFailureArgs(mgr)
	if hasSplat {
		return rootFailureUnknown
	}
	if hasFilterKw {
		return rootFailureFalse
	}
	if hasUnknownKw || excNode == nil {
		return rootFailureUnknown
	}
	return p.pythonRootFailureArg(entry, excNode)
}

// pythonRaisesExcludesAssertionError reports whether mgr is a positively bound
// expected-failure manager whose exception type argument is proven not to catch
// AssertionError (so a check after a raising call in the block is unreachable).
func (p pythonExpectedFailure) pythonRaisesExcludesAssertionError(mgr *node) bool {
	entry, ok := p.pythonExpectedFailureEntry(mgr)
	if !ok || contextEffect(entry) != fw.ExpectedFailure || len(entry.RootTypes) == 0 {
		return false
	}
	excNode, _, _, hasSplat := p.pythonExpectedFailureArgs(mgr)
	if hasSplat {
		return false
	}
	return p.pythonArgExcludesAssertionError(excNode)
}

// ValueDependsOn reports whether v transitively depends on target via Deps or Args.
func ValueDependsOn(v, target *Value) bool {
	if v == nil || target == nil {
		return false
	}
	seen := map[*Value]bool{v: true}
	queue := []*Value{v}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == target {
			return true
		}
		for _, next := range cur.Deps {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
		for _, next := range cur.Args {
			if next != nil && !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}

// IsBroadFailure derives whether c is a root expected-failure check whose
// caught failure value is not inspected by any other reachable non-inert check.
func (t *Test) IsBroadFailure(c *Check) bool {
	if t == nil || c == nil || c.Kind != "throws" || (c.Variant != "root_failure" && c.Variant != "any") {
		return false
	}
	if c.Caught == nil {
		return true
	}
	for _, other := range t.Checks {
		if other == c || t.IsIdle(other) || other.Kind == "inert" {
			continue
		}
		for _, op := range other.Operands {
			if ValueDependsOn(op, c.Caught) {
				return false
			}
		}
	}
	return true
}

// webExpectedFailureTypes extracts a canonical narrow JS builtin error identity
// ("js:builtin:<Name>") from a JS/TS toThrow matcher argument or constructor.
func (w webExpectedFailure) webExpectedFailureTypes(arg *node) []string {
	s := w.s
	if arg == nil || kind(arg) != "identifier" {
		return nil
	}
	name := s.text(arg)
	if s.bindings != nil && s.bindings.web != nil {
		if _, _, bound := (webBindingIndex{s}).lookup(arg); bound {
			return nil
		}
	}
	if isKnownNarrowJSBuiltinError(name) {
		return []string{"js:builtin:" + name}
	}
	return nil
}

func isAsyncOrGeneratorDecl(s source, decl, body *node) bool {
	if decl != nil {
		switch kind(decl) {
		case "generator_function_declaration", "generator_function":
			return true
		}
		for i := range decl.ChildCount() {
			ch := decl.Child(i)
			if ch != nil && kind(ch) == "async" {
				return true
			}
		}
	}
	if body == nil {
		return false
	}
	isGen := false
	traverse(body, func(n *node) bool {
		if isGen {
			return false
		}
		if n != body {
			switch kind(n) {
			case "function_definition", "function_declaration", "method_declaration", "method_definition",
				"function_item", "arrow_function", "function_expression", "lambda", "closure_expression",
				"func_literal", "anonymous_function", "lambda_expression", "lambda_literal":
				return false
			}
		}
		switch kind(n) {
		case "yield", "yield_expression", "yield_statement":
			isGen = true
			return false
		}
		return true
	})
	return isGen
}

func staticLiteralTruth(s source, cond *node) (val, known bool) {
	for cond != nil && kind(cond) == "parenthesized_expression" && cond.NamedChildCount() == 1 {
		cond = cond.NamedChild(0)
	}
	if cond == nil {
		return false, false
	}
	switch kind(cond) {
	case "true":
		return true, true
	case "false", "none", "null", "undefined":
		return false, true
	case "integer", "number", "integer_literal":
		raw := strings.TrimSpace(s.text(cond))
		if raw == "0" {
			return false, true
		}
		return isNonZeroNumber(raw), isNonZeroNumber(raw)
	case "string", "string_literal":
		raw := strings.TrimSpace(s.text(cond))
		if raw == `""` || raw == `''` {
			return false, true
		}
	}
	return false, false
}

func collectFailureExitInfo(b *builder, decl *node, params []string, body *node) (exits []Span, types []string, alwaysThrows bool) {
	if b == nil || body == nil {
		return nil, nil, false
	}
	s := b.source
	if isAsyncOrGeneratorDecl(s, decl, body) {
		return nil, nil, false
	}
	for _, st := range children(body) {
		switch kind(st) {
		case "raise_statement", "throw_statement":
			alwaysThrows = true
		case "expression_statement":
			if st.NamedChildCount() == 1 && kind(st.NamedChild(0)) == "throw_expression" {
				alwaysThrows = true
			}
		case "if_statement", "if_expression", "for_statement", "while_statement",
			"try_statement", "return_statement", "switch_statement", "match_statement", "with_statement":
			goto doneTop
		}
		if alwaysThrows {
			break
		}
	}
doneTop:
	pef := pythonExpectedFailure{b}
	wef := webExpectedFailure{s}
	recordExit := func(n *node) {
		switch kind(n) {
		case "raise_statement":
			exits = append(exits, s.span(n))
			if ch := children(n); len(ch) > 0 {
				var typeNode *node
				switch kind(ch[0]) {
				case "call":
					typeNode = field(ch[0], "function")
				case "identifier", "attribute":
					typeNode = ch[0]
				}
				if typeNode != nil {
					if kind(typeNode) == "identifier" && slices.Contains(params, s.text(typeNode)) {
						return
					}
					if builtin, isLocal, ok := pef.pythonBuiltinIdentity(typeNode); ok && !isLocal && isKnownNarrowPythonBuiltin(builtin) {
						id := "py:builtin:" + builtin
						if !slices.Contains(types, id) {
							types = append(types, id)
						}
					}
				}
			}
		case "throw_statement", "throw_expression":
			exits = append(exits, s.span(n))
			if ch := children(n); len(ch) > 0 && kind(ch[0]) == "new_expression" {
				if ctor := field(ch[0], "constructor"); kind(ctor) == "identifier" && !slices.Contains(params, s.text(ctor)) {
					for _, id := range wef.webExpectedFailureTypes(ctor) {
						if !slices.Contains(types, id) {
							types = append(types, id)
						}
					}
				}
			}
		case "control_transfer_statement":
			if n.ChildCount() > 0 && s.text(n.Child(0)) == "throw" {
				exits = append(exits, s.span(n))
			}
		case "macro_invocation":
			if s.text(field(n, "macro")) == "panic" {
				exits = append(exits, s.span(n))
			}
		case "call_expression":
			if s.text(field(n, "function")) == "panic" {
				exits = append(exits, s.span(n))
			}
		}
	}
	const maxFailureWalkSteps = 2048
	walkSteps := 0
	var walk func(*node)
	walk = func(n *node) {
		if n == nil || walkSteps >= maxFailureWalkSteps {
			return
		}
		walkSteps++
		if n != body {
			switch kind(n) {
			case "function_definition", "function_declaration", "method_declaration", "method_definition",
				"function_item", "arrow_function", "function_expression", "lambda", "closure_expression",
				"func_literal", "anonymous_function", "lambda_expression", "lambda_literal",
				"try_statement", "try_expression":
				// Locally caught raises/throws inside try blocks or nested closures
				// are not proven escaping failure exits of this callee.
				return
			}
		}
		switch kind(n) {
		case "block", "statement_block", "compound_statement":
			for _, st := range children(n) {
				if walkSteps >= maxFailureWalkSteps {
					return
				}
				switch kind(st) {
				case "return_statement", "break_statement", "continue_statement":
					return
				case "raise_statement", "throw_statement":
					recordExit(st)
					return
				case "expression_statement":
					if st.NamedChildCount() == 1 && kind(st.NamedChild(0)) == "throw_expression" {
						recordExit(st.NamedChild(0))
						return
					}
					walk(st)
				default:
					walk(st)
				}
			}
			return
		case "if_statement", "elif_clause":
			cond := field(n, "condition")
			cons := field(n, "consequence")
			if val, known := staticLiteralTruth(s, cond); known {
				if val {
					walk(cons)
					return
				}
				for _, ch := range children(n) {
					if cond != nil && ch.StartByte() == cond.StartByte() && ch.EndByte() == cond.EndByte() {
						continue
					}
					if cons != nil && ch.StartByte() == cons.StartByte() && ch.EndByte() == cons.EndByte() {
						continue
					}
					walk(ch)
				}
				return
			}
			for _, ch := range children(n) {
				if cond != nil && ch.StartByte() == cond.StartByte() && ch.EndByte() == cond.EndByte() {
					continue
				}
				walk(ch)
			}
			return
		case "raise_statement", "throw_statement", "throw_expression",
			"control_transfer_statement", "macro_invocation", "call_expression":
			recordExit(n)
		}
		for _, ch := range children(n) {
			walk(ch)
		}
	}
	walk(body)
	return exits, types, alwaysThrows
}

// OperationCompatibleFailure reports whether op can satisfy the expected-failure
// contract c. Returns (false, false) when typed compatibility is unresolved.
func OperationCompatibleFailure(op *Operation, c *Check) (compatible, known bool) {
	if op == nil || c == nil || c.Kind != "throws" {
		return false, true
	}
	if op.Total || op.MockSetup {
		return false, true
	}
	switch c.Variant {
	case "root_failure", "any":
		return true, true
	case "warning":
		return false, false
	}
	if len(c.ExpectedFailures) == 0 {
		return false, false
	}
	for _, ft := range op.FailureTypes {
		if slices.Contains(c.ExpectedFailures, ft) {
			return true, true
		}
	}
	return false, false
}

// CompetingFailure derives a second failure site strictly inside c's own
// expected_failure Region from r.Operations and resolved callee FailureExits,
// matching the YAML check.competing_failure predicate without storing detector
// conclusions on Check.
func (t *Test) CompetingFailure(c *Check) (*Span, string) {
	if t == nil || c == nil || c.Kind != "throws" {
		return nil, ""
	}
	for _, r := range t.Regions {
		if r.Kind != "expected_failure" || !slices.Contains(r.Checks, c) {
			continue
		}
		var mayFail []*Operation
		for _, op := range r.Operations {
			if ok, known := OperationCompatibleFailure(op, c); known && ok {
				mayFail = append(mayFail, op)
			}
		}
		if len(mayFail) >= 1 && len(mayFail[0].FailureExits) >= 2 {
			sp := mayFail[0].FailureExits[1]
			return &sp, mayFail[0].Name + " second failure exit"
		}
		if len(mayFail) >= 2 {
			sp := mayFail[0].Span
			return &sp, mayFail[0].Name
		}
	}
	return nil, ""
}

// linkExpectedFailureClosureDeps attaches the resolved call results of a
// single-call-expression expected-failure arrow closure to its Check.Subject
// value so ReachesDetail checks actual shared dependencies instead of treating
// the callback wrapper itself as an opaque unknown.
func linkExpectedFailureClosureDeps(steps []instruction) {
	var subj *Value
	for _, st := range steps {
		if st.check == nil || len(st.check.Operands) == 0 || st.check.Operands[0] == nil {
			continue
		}
		op := st.check.Operands[0]
		if op.Kind == "closure" {
			subj = op
			break
		}
		if op.Kind == "exception" && len(op.Deps) == 1 && op.Deps[0] != nil && op.Deps[0].Kind == "closure" {
			subj = op.Deps[0]
			break
		}
	}
	if subj == nil {
		return
	}
	for _, st := range steps {
		if st.operation != nil {
			for _, r := range st.operation.Results {
				if r != nil && !slices.Contains(subj.Deps, r) {
					subj.Deps = append(subj.Deps, r)
				}
			}
		}
	}
}

// pythonExceptionParents is the documented single-inheritance hierarchy of
// Python's builtin exceptions below Exception and BaseException.
// https://docs.python.org/3/library/exceptions.html#exception-hierarchy
var pythonExceptionParents = map[string]string{
	"GeneratorExit":     "BaseException",
	"KeyboardInterrupt": "BaseException",
	"SystemExit":        "BaseException",

	"ArithmeticError":    "Exception",
	"FloatingPointError": "ArithmeticError",
	"OverflowError":      "ArithmeticError",
	"ZeroDivisionError":  "ArithmeticError",

	"AssertionError":      "Exception",
	"AttributeError":      "Exception",
	"BufferError":         "Exception",
	"EOFError":            "Exception",
	"ImportError":         "Exception",
	"ModuleNotFoundError": "ImportError",
	"LookupError":         "Exception",
	"IndexError":          "LookupError",
	"KeyError":            "LookupError",
	"MemoryError":         "Exception",
	"NameError":           "Exception",
	"UnboundLocalError":   "NameError",

	"OSError":                "Exception",
	"BlockingIOError":        "OSError",
	"ChildProcessError":      "OSError",
	"ConnectionError":        "OSError",
	"BrokenPipeError":        "ConnectionError",
	"ConnectionAbortedError": "ConnectionError",
	"ConnectionRefusedError": "ConnectionError",
	"ConnectionResetError":   "ConnectionError",
	"FileExistsError":        "OSError",
	"FileNotFoundError":      "OSError",
	"InterruptedError":       "OSError",
	"IsADirectoryError":      "OSError",
	"NotADirectoryError":     "OSError",
	"PermissionError":        "OSError",
	"ProcessLookupError":     "OSError",
	"TimeoutError":           "OSError",

	"ReferenceError":      "Exception",
	"RuntimeError":        "Exception",
	"NotImplementedError": "RuntimeError",
	"RecursionError":      "RuntimeError",
	"StopAsyncIteration":  "Exception",
	"StopIteration":       "Exception",
	"SyntaxError":         "Exception",
	"IndentationError":    "SyntaxError",
	"TabError":            "IndentationError",
	"SystemError":         "Exception",
	"TypeError":           "Exception",

	"ValueError":            "Exception",
	"UnicodeError":          "ValueError",
	"UnicodeDecodeError":    "UnicodeError",
	"UnicodeEncodeError":    "UnicodeError",
	"UnicodeTranslateError": "UnicodeError",

	"Warning":                   "Exception",
	"BytesWarning":              "Warning",
	"DeprecationWarning":        "Warning",
	"EncodingWarning":           "Warning",
	"FutureWarning":             "Warning",
	"ImportWarning":             "Warning",
	"PendingDeprecationWarning": "Warning",
	"ResourceWarning":           "Warning",
	"RuntimeWarning":            "Warning",
	"SyntaxWarning":             "Warning",
	"UnicodeWarning":            "Warning",
	"UserWarning":               "Warning",
}

// canonicalPythonException resolves the names Python binds to OSError itself.
func canonicalPythonException(name string) string {
	if name == "IOError" || name == "EnvironmentError" {
		return "OSError"
	}
	return name
}

func isKnownNarrowPythonBuiltin(name string) bool {
	return pythonExceptionParents[canonicalPythonException(name)] != ""
}

// pythonSubclass reports whether known builtin sub is sup or derives from it.
func pythonSubclass(sub, sup string) bool {
	sup = canonicalPythonException(sup)
	for name := canonicalPythonException(sub); name != ""; name = pythonExceptionParents[name] {
		if name == sup {
			return true
		}
	}
	return false
}

// matchPythonBuiltin compares an explicitly raised builtin with one expected
// builtin. Both names must be known.
func matchPythonBuiltin(expected, raised string) clauseMatchKind {
	expected, raised = canonicalPythonException(expected), canonicalPythonException(raised)
	switch raised {
	case "UnicodeDecodeError", "UnicodeEncodeError", "UnicodeTranslateError":
		// Construction raises TypeError unless every field is supplied.
		if expected == "TypeError" || pythonSubclass(raised, expected) {
			return clauseUncertain
		}
	case "OSError":
		// OSError(errno, message) constructs the subclass for that errno.
		if expected != raised && pythonSubclass(expected, raised) {
			return clauseUncertain
		}
	}
	if pythonSubclass(raised, expected) {
		return clauseDefinite
	}
	return clauseNo
}

// ExitPrecedes reports whether ex precedes c in c's region or an enclosing
// active region (requiring ex.Unconditional for enclosing regions and stopping
// at handler/cleanup boundaries). An exit that a path caught precedes each later
// check in a block that it left, also if a function raised it that the block calls.
func (t *Test) ExitPrecedes(ex *Exit, c *Check) bool {
	if t == nil || ex == nil || ex.Region == nil || c == nil {
		return false
	}
	ord, hasOrd := t.checkOrder[c]
	if !hasOrd || ex.Order >= ord {
		return false
	}
	if ex.GoesOn != nil {
		return t.leavesBehind(ex, c)
	}
	if slices.Contains(ex.Region.Checks, c) {
		return true
	}
	return ex.Unconditional && t.RegionEncloses(ex.Region, c)
}

// leavesBehind says that a caught exit left a block that c is in, without
// crossing cleanup or handler boundaries where execution still runs.
func (t *Test) leavesBehind(ex *Exit, c *Check) bool {
	at := slices.IndexFunc(t.Regions, func(r *Region) bool { return slices.Contains(r.Checks, c) })
	if at < 0 {
		return false
	}
	for block := t.Regions[at]; block != nil && block != ex.GoesOn; block = block.Parent {
		for from := ex.Region; from != nil && from != ex.GoesOn; from = from.Parent {
			if from == block {
				return true
			}
		}
		if block.Kind == "cleanup" || block.Kind == "handler" {
			break
		}
	}
	return false
}
