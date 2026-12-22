package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Replacement steps are parsed from a double's own call syntax. The frame
// applies them in execution order. A trailing "?" step means the installed
// callable may reach the original implementation.
const (
	doublePath    = "path"   // the target is one dotted import path
	doubleObject  = "object" // the target is an object and a member name
	doubleSpy     = "spy"    // installs a wrapper that calls through
	doubleSet     = "set"    // every later call uses the double
	doubleSetAny  = "set?"
	doubleOnce    = "once" // the next call uses the double
	doubleOnceAny = "once?"
	doubleStart   = "start"   // a held patcher becomes active
	doubleStop    = "stop"    // a patcher or spy restores the original
	doubleKeep    = "keep"    // behavior is unchanged
	doubleReset   = "unknown" // behavior afterwards depends on the runner version
)

func joinSteps(steps ...string) string { return strings.Join(steps, ";") }

// callFree reports that evaluating a function literal's body cannot invoke
// another function, so it cannot delegate to what it replaces.
func callFree(n *node) bool {
	free := true
	traverse(n, func(c *node) bool {
		switch kind(c) {
		case "call", "call_expression", "new_expression", "await", "await_expression", "yield", "yield_expression":
			free = false
		}
		return free
	})
	return free
}

func isWebFunction(n *node) bool {
	return kind(n) == "arrow_function" || kind(n) == "function_expression"
}

// webDoubleStep classifies one method of the shared Jest and Vitest mock API.
func webDoubleStep(method string, args []*node, runner string) string {
	closed := len(args) == 1 && isWebFunction(args[0]) && callFree(args[0])
	switch method {
	case "mockReturnValue", "mockResolvedValue", "mockRejectedValue", "mockReturnThis":
		return doubleSet
	case "mockReturnValueOnce", "mockResolvedValueOnce", "mockRejectedValueOnce":
		return doubleOnce
	case "mockImplementation":
		// Jest substitutes undefined. Some Vitest versions call through.
		if closed || len(args) == 0 && runner == "jest" {
			return doubleSet
		}
		return doubleSetAny
	case "mockImplementationOnce":
		if closed {
			return doubleOnce
		}
		return doubleOnceAny
	case "mockRestore":
		return doubleStop
	case "mockClear", "mockName":
		return doubleKeep
	case "mockReset", "withImplementation":
		return doubleReset
	}
	return ""
}

func webSpyRunner(s source, call *node) string {
	switch s.text(field(call, "function")) {
	case "jest.spyOn":
		return "jest"
	case "vi.spyOn":
		return "vi"
	}
	return ""
}

// webDoubleCall gives a configuration chain on spyOn the identity of the spy
// it returns, and marks later configuration calls on a named spy.
func webDoubleCall(s source, n, fn *node, t *term, d int) {
	if webSpyRunner(s, n) != "" {
		t.double = doubleSpy
		return
	}
	if kind(fn) != "member_expression" {
		return
	}
	var links []*node
	root := n
	for kind(root) == "call_expression" && webSpyRunner(s, root) == "" {
		member := field(root, "function")
		if kind(member) != "member_expression" || len(links) >= 16 {
			return
		}
		links = append([]*node{root}, links...)
		root = field(member, "object")
	}
	runner := webSpyRunner(s, root)
	steps := []string{doubleSpy}
	var config []*node
	for _, link := range links {
		args := children(field(link, "arguments"))
		step := webDoubleStep(s.text(field(field(link, "function"), "property")), args, runner)
		if step == "" {
			return
		}
		steps = append(steps, step)
		config = append(config, args...)
	}
	if runner == "" {
		if len(links) == 1 {
			t.double = steps[1]
		}
		return
	}
	spy := s.term(root, d+1)
	spy.at, spy.raw = t.at, t.raw
	spy.args = append(spy.args, s.terms(config, d+1)...)
	spy.double = joinSteps(steps...)
	*t = spy
}

// pythonImported resolves a callee through the file's unshadowed imports.
func pythonImported(s source, fn *node) (fw.Entry, bool) {
	base, suffix, _ := strings.Cut(s.text(fn), ".")
	target := s.pyImports[base]
	if target == "" || s.pyShadow[base] {
		return fw.Entry{}, false
	}
	if suffix != "" {
		target += "." + suffix
	}
	return pythonImportLookup(s.fw, target)
}

// pythonDoubleCall classifies unittest.mock patchers and monkeypatch.setattr.
func pythonDoubleCall(s source, n, fn *node, t *term, d int) {
	method := ""
	if kind(fn) == "attribute" {
		method = s.text(field(fn, "attribute"))
	}
	if method == "start" {
		if obj := field(fn, "object"); kind(obj) == "call" {
			if inner := s.term(obj, d+1); inner.double != "" && !strings.HasSuffix(inner.double, doubleStart) {
				inner.at, inner.raw = t.at, t.raw
				inner.double = joinSteps(inner.double, doubleStart)
				*t = inner
			}
		}
		return
	}
	args := children(field(n, "arguments"))
	if e, ok := pythonImported(s, fn); ok && e.Effect == fw.Replacement {
		switch method {
		case "object":
			t.double = joinSteps(doubleObject, pythonDoubleStep(s, args, 2, "new"))
		case "multiple":
		default:
			t.double = joinSteps(doublePath, pythonDoubleStep(s, args, 1, "new"))
		}
		return
	}
	if method != "setattr" {
		return
	}
	if leadingPositional(args) >= 3 {
		t.double = joinSteps(doubleObject, pythonDoubleStep(s, args, 2, "value"))
	} else if leadingPositional(args) == 2 && !pythonHasKeyword(s, args, "value") {
		t.double = joinSteps(doublePath, pythonDoubleStep(s, args, 1, "value"))
	}
}

func pythonHasKeyword(s source, args []*node, name string) bool {
	for _, a := range args {
		if kind(a) == "keyword_argument" && s.text(field(a, "name")) == name {
			return true
		}
	}
	return false
}

// pythonDoubleStep proves that the installed object never calls the original.
// Without an explicit object, patch installs a mock configured by keywords.
func pythonDoubleStep(s source, args []*node, at int, keyword string) string {
	for i, a := range args {
		switch kind(a) {
		case "list_splat", "dictionary_splat":
			return doubleSetAny
		case "keyword_argument":
			switch s.text(field(a, "name")) {
			case keyword:
				return pythonReplacementStep(s, field(a, "value"))
			case "new_callable":
				if e, ok := pythonImported(s, field(a, "value")); !ok || e.Effect != fw.Double {
					return doubleSetAny
				}
			}
		default:
			if i == at {
				return pythonReplacementStep(s, a)
			}
		}
	}
	return pythonMockStep(s, args)
}

func pythonReplacementStep(s source, n *node) string {
	switch kind(n) {
	case "string", "integer", "float", "true", "false", "none":
		return doubleSet
	case "lambda":
		if callFree(n) {
			return doubleSet
		}
	case "call":
		if e, ok := pythonImported(s, field(n, "function")); ok && e.Effect == fw.Double {
			return pythonMockStep(s, children(field(n, "arguments")))
		}
	}
	return doubleSetAny
}

// A mock returns its configured value unless it wraps an object or its side
// effect is itself callable.
func pythonMockStep(s source, args []*node) string {
	for _, a := range args {
		if kind(a) == "dictionary_splat" || kind(a) == "list_splat" {
			return doubleSetAny
		}
		if kind(a) != "keyword_argument" {
			continue
		}
		switch s.text(field(a, "name")) {
		case "wraps":
			return doubleSetAny
		case "side_effect":
			value := field(a, "value")
			switch kind(value) {
			case "list", "tuple", "none":
			case "lambda":
				if !callFree(value) {
					return doubleSetAny
				}
			default:
				if !(&builder{source: s, shadow: s.pyShadow}).pythonRaiseIsExceptionSubclass(value) {
					return doubleSetAny
				}
			}
		}
	}
	return doubleSet
}

// pythonPatchManager reports whether a with-item installs a replacement.
func (b *builder) pythonPatchManager(mgr *node) bool {
	e, ok := b.pythonImportEntry(b.text(field(mgr, "function")))
	return ok && e.Effect == fw.Replacement
}

// monkeypatchContext recognizes a scope whose named handle undoes its patches
// when the block ends. The frame decides whether the receiver is the fixture.
func (b *builder) monkeypatchContext(mgr *node) bool {
	return kind(mgr) == "call" && strings.HasSuffix(b.text(field(mgr, "function")), ".context")
}

func doubleScope(at Span, variant string) event {
	return event{op: "double", at: at, variant: variant}
}

// pythonPatchDecorators applies patch decorators around the test body. The
// decorator nearest the function enters first, and class decorators follow.
// Each default mock is injected as the next positional parameter.
func (b *builder) pythonPatchDecorators(u *unit, n *node, body []event) []event {
	defs := []*node{n}
	params := u.params
	if class := pythonEnclosingClass(n); class != nil {
		defs = append(defs, class)
		params = params[min(1, len(params)):]
	}
	// An unmodeled decorator may supply or drop arguments of its own.
	aligned := true
	var enter, exit []event
	var patches []*node
	for _, def := range defs {
		if kind(def.Parent()) != "decorated_definition" {
			continue
		}
		decorators := children(def.Parent())
		for i := len(decorators) - 1; i >= 0; i-- {
			if kind(decorators[i]) != "decorator" {
				continue
			}
			call := decorators[i].NamedChild(0)
			fn := b.text(call)
			if kind(call) == "call" {
				fn = b.text(field(call, "function"))
			}
			if e, ok := b.pythonDecoratorEntry(fn); ok && kind(call) == "call" && e.Effect == fw.Replacement {
				patches = append(patches, call)
			} else if (!ok || e.Effect != fw.ScopedState) && !b.pythonMark(fn) {
				aligned = false
			}
		}
	}
	for _, p := range patches {
		at := b.span(p)
		t := b.term(p, 0)
		install := event{op: "eval", at: at, args: []term{t}}
		newAt := 1
		if strings.HasPrefix(t.double, doubleObject) {
			newAt = 2
		}
		args := children(field(p, "arguments"))
		injects := t.double != "" && leadingPositional(args) <= newAt && !pythonHasKeyword(b.source, args, "new")
		if injects && aligned && len(params) > 0 {
			install = event{op: "bind", at: at, names: []string{params[0]}, args: []term{t}}
			params = params[1:]
		}
		enter = append(enter, install, doubleScope(at, "enter"))
		exit = append([]event{doubleScope(at, "exit")}, exit...)
	}
	return append(append(enter, body...), exit...)
}

// Marks pass a test's positional parameters through.
func (b *builder) pythonMark(fn string) bool {
	base, rest, _ := strings.Cut(fn, ".")
	return strings.HasPrefix(b.pyImports[base]+"."+rest, "pytest.mark.")
}
