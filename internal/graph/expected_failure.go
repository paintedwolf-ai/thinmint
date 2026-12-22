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

func isKnownNarrowPythonBuiltin(name string) bool {
	switch name {
	case "ArithmeticError", "AssertionError", "AttributeError", "BlockingIOError",
		"BrokenPipeError", "BufferError", "BytesWarning", "ChildProcessError",
		"ConnectionAbortedError", "ConnectionError", "ConnectionRefusedError",
		"ConnectionResetError", "DeprecationWarning", "EOFError", "EncodingWarning",
		"FileExistsError", "FileNotFoundError", "FloatingPointError", "FutureWarning",
		"GeneratorExit", "IOError", "ImportError", "ImportWarning", "IndentationError",
		"IndexError", "InterruptedError", "IsADirectoryError", "KeyError",
		"KeyboardInterrupt", "LookupError", "MemoryError", "ModuleNotFoundError",
		"NameError", "NotADirectoryError", "NotImplementedError", "OSError",
		"OverflowError", "PendingDeprecationWarning", "PermissionError",
		"ProcessLookupError", "RecursionError", "ReferenceError", "ResourceWarning",
		"RuntimeError", "RuntimeWarning", "StopAsyncIteration", "StopIteration",
		"SyntaxError", "SyntaxWarning", "SystemError", "SystemExit", "TabError",
		"TimeoutError", "TypeError", "UnboundLocalError", "UnicodeDecodeError",
		"UnicodeEncodeError", "UnicodeError", "UnicodeTranslateError",
		"UnicodeWarning", "UserWarning", "ValueError", "Warning", "ZeroDivisionError":
		return true
	}
	return false
}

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

func hasCheckStep(steps []instruction) bool {
	for _, s := range steps {
		if s.op == "check" && s.check != nil && s.check.Kind != "inert" {
			return true
		}
		if hasCheckStep(s.body) || hasCheckStep(s.other) || hasCheckStep(s.cleanup) {
			return true
		}
	}
	return false
}

func hasCallStep(steps []instruction) bool {
	for _, s := range steps {
		if s.operation != nil && !s.operation.Total {
			return true
		}
		if hasCallStep(s.body) || hasCallStep(s.other) {
			return true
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

func collectFailureExits(s source, body *node) []Span {
	if body == nil {
		return nil
	}
	var exits []Span
	traverse(body, func(n *node) bool {
		if n != body {
			switch kind(n) {
			case "function_definition", "function_declaration", "method_declaration", "method_definition",
				"function_item", "arrow_function", "function_expression", "lambda", "closure_expression",
				"func_literal", "anonymous_function", "lambda_expression", "lambda_literal":
				return false
			}
		}
		switch kind(n) {
		case "raise_statement", "throw_statement", "throw_expression":
			exits = append(exits, s.span(n))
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
		return true
	})
	return exits
}

func countThrows(events []event, out *[]Span) {
	for _, e := range events {
		if e.op == "throw" {
			*out = append(*out, e.at)
		}
		if len(e.body) > 0 {
			countThrows(e.body, out)
		}
		if len(e.other) > 0 {
			countThrows(e.other, out)
		}
		if len(e.cleanup) > 0 {
			countThrows(e.cleanup, out)
		}
	}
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
			if !op.Total && !op.MockSetup {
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
