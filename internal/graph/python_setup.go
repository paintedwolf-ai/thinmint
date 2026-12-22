package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type pyClassInfo struct {
	node          *node
	name          string
	bases         []*node
	methods       map[string]bool
	marks         []*node
	setUp         *node
	setUpClass    *node
	tearDown      *node
	tearDownClass *node
}

type pyClassIndex struct {
	byID        map[uintptr]*pyClassInfo
	byName      map[string]*pyClassInfo
	moduleMarks []*node
}

func pythonExtractMarkValues(s source, stmt *node) []*node {
	if kind(stmt) != "expression_statement" || stmt.NamedChildCount() != 1 {
		return nil
	}
	assign := stmt.NamedChild(0)
	if kind(assign) != "assignment" {
		return nil
	}
	if s.text(field(assign, "left")) != "pytestmark" {
		return nil
	}
	rhs := field(assign, "right")
	if rhs == nil {
		return nil
	}
	if kind(rhs) == "list" || kind(rhs) == "tuple" {
		return children(rhs)
	}
	return []*node{rhs}
}

func (b *builder) pythonClassSetupIndex(root *node) *pyClassIndex {
	idx := &pyClassIndex{
		byID:   map[uintptr]*pyClassInfo{},
		byName: map[string]*pyClassInfo{},
	}
	for _, stmt := range children(root) {
		if ms := pythonExtractMarkValues(b.source, stmt); len(ms) > 0 {
			idx.moduleMarks = append(idx.moduleMarks, ms...)
		}
	}
	traverse(root, func(n *node) bool {
		if kind(n) != "class_definition" {
			return true
		}
		info := &pyClassInfo{
			node:    n,
			name:    b.text(field(n, "name")),
			bases:   children(field(n, "superclasses")),
			methods: map[string]bool{},
		}
		for _, member := range children(field(n, "body")) {
			if ms := pythonExtractMarkValues(b.source, member); len(ms) > 0 {
				info.marks = append(info.marks, ms...)
				continue
			}
			fn := member
			if kind(fn) == "decorated_definition" {
				fn = field(fn, "definition")
			}
			if kind(fn) != "function_definition" {
				continue
			}
			mName := b.text(field(fn, "name"))
			if mName != "" {
				info.methods[mName] = true
			}
			switch mName {
			case "setUp":
				info.setUp = fn
			case "setUpClass":
				info.setUpClass = fn
			case "tearDown":
				info.tearDown = fn
			case "tearDownClass":
				info.tearDownClass = fn
			}
		}
		idx.byID[n.Id()] = info
		if info.name != "" {
			if _, exists := idx.byName[info.name]; exists {
				idx.byName[info.name] = nil
			} else {
				idx.byName[info.name] = info
			}
		}
		return true
	})
	return idx
}

func pythonEnclosingClass(n *node) *node {
	p := n.Parent()
	if kind(p) == "decorated_definition" {
		p = p.Parent()
	}
	if kind(p) == "block" && kind(p.Parent()) == "class_definition" {
		return p.Parent()
	}
	return nil
}

func (b *builder) pythonReceiver(fn *node) string {
	args := children(field(fn, "parameters"))
	if len(args) > 0 && kind(args[0]) == "identifier" {
		return b.text(args[0])
	}
	return ""
}

func (b *builder) pythonHook(fn *node) SetupHook {
	return SetupHook{
		At:       b.span(fn),
		Body:     field(fn, "body"),
		Receiver: b.pythonReceiver(fn),
	}
}

func (idx *pyClassIndex) enclosing(start int) *pyClassInfo {
	if idx == nil {
		return nil
	}
	var best *pyClassInfo
	for _, info := range idx.byID {
		if info == nil || info.node == nil {
			continue
		}
		cs, ce := int(info.node.StartByte()), int(info.node.EndByte())
		if cs <= start && start < ce {
			if best == nil || (ce-cs) < int(best.node.EndByte()-best.node.StartByte()) {
				best = info
			}
		}
	}
	return best
}

func (info *pyClassInfo) mayInheritTestCase(textOf func(*node) string) bool {
	if info == nil {
		return false
	}
	for _, base := range info.bases {
		if kind(base) == "identifier" && textOf(base) == "object" {
			continue
		}
		return true
	}
	return false
}

func pythonIsStdlibTestCaseBase(s source, base *node) bool {
	if base == nil || s.pyImports == nil {
		return false
	}
	isStdlibTarget := func(target string) bool {
		return target == "unittest.TestCase" ||
			target == "unittest.case.TestCase" ||
			target == "unittest.IsolatedAsyncioTestCase" ||
			target == "unittest.async_case.IsolatedAsyncioTestCase"
	}
	switch kind(base) {
	case "identifier":
		return isStdlibTarget(s.pyImports[s.text(base)])
	case "attribute":
		attr := s.text(field(base, "attribute"))
		obj := field(base, "object")
		if kind(obj) == "identifier" {
			if mod := s.pyImports[s.text(obj)]; mod != "" && isStdlibTarget(mod+"."+attr) {
				return true
			}
		}
		if kind(obj) == "attribute" {
			innerAttr := s.text(field(obj, "attribute"))
			root := field(obj, "object")
			if kind(root) == "identifier" {
				if mod := s.pyImports[s.text(root)]; mod != "" && isStdlibTarget(mod+"."+innerAttr+"."+attr) {
					return true
				}
			}
		}
	}
	return false
}

func pythonInheritsStdlibTestCase(s source, cls *node) bool {
	if cls == nil {
		return false
	}
	visited := map[uintptr]bool{}
	var walk func(cur *node, depth int) bool
	walk = func(cur *node, depth int) bool {
		if cur == nil || depth > 16 || visited[cur.Id()] {
			return false
		}
		visited[cur.Id()] = true
		for _, base := range children(field(cur, "superclasses")) {
			if pythonIsStdlibTestCaseBase(s, base) {
				return true
			}
			if kind(base) == "identifier" && s.pyClasses != nil {
				if local := s.pyClasses.byName[s.text(base)]; local != nil && local.node != nil {
					if walk(local.node, depth+1) {
						return true
					}
				}
			}
		}
		return false
	}
	return walk(cls, 0)
}

func (b *builder) isPythonStdlibTestCase(base *node) bool {
	return pythonIsStdlibTestCaseBase(b.source, base)
}

func (b *builder) isPythonPlainRoot(base *node) bool {
	return kind(base) == "identifier" && b.text(base) == "object"
}

func (b *builder) pythonCallsSuperHook(fn *node, hookName string) bool {
	if fn == nil {
		return false
	}
	found := false
	traverse(field(fn, "body"), func(n *node) bool {
		if found {
			return false
		}
		if kind(n) == "call" {
			target := field(n, "function")
			if kind(target) == "attribute" && b.text(field(target, "attribute")) == hookName {
				obj := field(target, "object")
				if kind(obj) == "call" && b.text(field(obj, "function")) == "super" {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

func (b *builder) pythonIsSuperHookCall(n *node) bool {
	target := field(n, "function")
	if kind(target) != "attribute" {
		return false
	}
	switch b.text(field(target, "attribute")) {
	case "setUp", "setUpClass", "tearDown", "tearDownClass":
	default:
		return false
	}
	obj := field(target, "object")
	return kind(obj) == "call" && b.text(field(obj, "function")) == "super"
}

func (b *builder) pythonSetupScope(_ *unit, n *node) SetupScope {
	clsNode := pythonEnclosingClass(n)
	if clsNode == nil || b.pyClasses == nil {
		return SetupScope{}
	}
	info := b.pyClasses.byID[clsNode.Id()]
	if info == nil {
		return SetupScope{}
	}
	receiver := b.pythonReceiver(n)
	scope := SetupScope{Receiver: receiver}

	// Resolve the inheritance chain (child-first) to find known local bases,
	// whether this class inherits from unittest.TestCase, and whether any
	// base class lives in an untracked file or cannot be resolved statically.
	var chain []*pyClassInfo
	visited := map[uintptr]bool{}
	hasUntrackedBase := false
	isTestCase := false

	cur := info
	for depth := 0; depth < 16 && cur != nil; depth++ {
		if visited[cur.node.Id()] {
			hasUntrackedBase = true
			break
		}
		visited[cur.node.Id()] = true
		chain = append(chain, cur)
		if len(cur.bases) == 0 {
			break
		}
		if len(cur.bases) > 1 {
			// Multiple inheritance: check if all bases are known stdlib/plain roots.
			for _, base := range cur.bases {
				if b.isPythonStdlibTestCase(base) {
					isTestCase = true
					continue
				}
				if b.isPythonPlainRoot(base) {
					continue
				}
				hasUntrackedBase = true
			}
			break
		}
		base := cur.bases[0]
		if b.isPythonStdlibTestCase(base) {
			isTestCase = true
			break
		}
		if b.isPythonPlainRoot(base) {
			break
		}
		if kind(base) == "identifier" {
			if local, ok := b.pyClasses.byName[b.text(base)]; ok && local != nil {
				cur = local
				continue
			}
		}
		hasUntrackedBase = true
		break
	}

	if hasUntrackedBase {
		scope.Unknowns = append(scope.Unknowns, event{
			op:   "unknown",
			at:   b.span(clsNode),
			name: "inherited setup",
		})
	}

	if !isTestCase && !hasUntrackedBase {
		return scope
	}

	// Collect hooks along the known chain. For each lifecycle phase, start at
	// the nearest defining class and walk up only while super().<hook>() is called.
	collectPhase := func(get func(*pyClassInfo) *node, hookName string) []*node {
		var hooks []*node
		for i, c := range chain {
			fn := get(c)
			if fn == nil {
				continue
			}
			hooks = append(hooks, fn)
			if !b.pythonCallsSuperHook(fn, hookName) {
				break
			}
			_ = i
		}
		// Reverse so parent hooks run before child hooks for setup.
		slices.Reverse(hooks)
		return hooks
	}

	for _, fn := range collectPhase(func(c *pyClassInfo) *node { return c.setUpClass }, "setUpClass") {
		scope.Before = append(scope.Before, b.pythonHook(fn))
	}
	for _, fn := range collectPhase(func(c *pyClassInfo) *node { return c.setUp }, "setUp") {
		scope.Before = append(scope.Before, b.pythonHook(fn))
	}

	// Teardown runs child-before-parent, and tearDown before tearDownClass.
	tearDowns := collectPhase(func(c *pyClassInfo) *node { return c.tearDown }, "tearDown")
	slices.Reverse(tearDowns)
	for _, fn := range tearDowns {
		scope.After = append(scope.After, b.pythonHook(fn))
	}
	tearDownClasses := collectPhase(func(c *pyClassInfo) *node { return c.tearDownClass }, "tearDownClass")
	slices.Reverse(tearDownClasses)
	for _, fn := range tearDownClasses {
		scope.After = append(scope.After, b.pythonHook(fn))
	}

	return scope
}

func (b *builder) pythonDeclaredRows(_ *unit, n *node) (DeclaredRows, bool) {
	if kind(n.Parent()) != "decorated_definition" {
		return DeclaredRows{}, false
	}
	var out DeclaredRows
	found := false
	for _, dec := range children(n.Parent()) {
		if kind(dec) != "decorator" {
			continue
		}
		item := dec.NamedChild(0)
		a := field(item, "arguments")
		if kind(item) == "call" {
			item = field(item, "function")
		}
		entry, _ := b.pythonDecoratorEntry(b.text(item))
		if entry.Registration != "rows" {
			continue
		}
		if a == nil || a.NamedChildCount() < 2 {
			return DeclaredRows{Unknown: true}, true
		}
		if found {
			// Stacked parametrize decorators form a Cartesian product; keep unknown.
			return DeclaredRows{Unknown: true}, true
		}
		found = true
		var params []string
		namesNode := a.NamedChild(0)
		if kind(namesNode) == "list" || kind(namesNode) == "tuple" {
			for _, item := range children(namesNode) {
				params = append(params, strings.TrimSpace(trim(b.text(item))))
			}
		} else {
			for _, p := range strings.Split(trim(b.text(namesNode)), ",") {
				params = append(params, strings.TrimSpace(p))
			}
		}
		rows, ok := b.literalRows(a.NamedChild(1))
		out = DeclaredRows{
			Params:  params,
			Rows:    rows,
			Unknown: !ok,
		}
	}
	return out, found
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
func pythonPatchManager(b *builder, mgr *node) bool {
	e, ok := b.pythonImportEntry(b.text(field(mgr, "function")))
	return ok && e.Effect == fw.Replacement
}

// monkeypatchContext recognizes a scope whose named handle undoes its patches
// when the block ends. The frame decides whether the receiver is the fixture.
func monkeypatchContext(b *builder, mgr *node) bool {
	return kind(mgr) == "call" && strings.HasSuffix(b.text(field(mgr, "function")), ".context")
}

// pythonDoubleBlock brackets the interval in which a with-item patches. An
// item bound to a name has already been evaluated by that binding.
func pythonDoubleBlock(b *builder, mgr, alias *node, enter, exits []event) (entered, exited []event) {
	patches := pythonPatchManager(b, mgr)
	if !patches && (alias == nil || !monkeypatchContext(b, mgr)) {
		return enter, exits
	}
	at := b.span(mgr)
	if alias == nil {
		enter = append(enter, event{op: "eval", at: at, args: []term{b.term(mgr, 0)}})
	}
	return append(enter, doubleScope(at, "enter")), append([]event{doubleScope(at, "exit")}, exits...)
}

// doubleAttempt marks events whose block may end early and still continue.
func doubleAttempt(at Span, body ...event) []event {
	return append(append([]event{doubleScope(at, "attempt")}, body...), doubleScope(at, "attempted"))
}

func doubleScope(at Span, variant string) event {
	return event{op: "double", at: at, variant: variant}
}

// pythonPatchDecorators applies patch decorators around the test body. The
// decorator nearest the function enters first, and class decorators follow.
// Each default mock is injected as the next positional parameter.
func pythonPatchDecorators(b *builder, u *unit, n *node, body []event) []event {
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
			} else if (!ok || e.Effect != fw.ScopedState) && !pythonMark(b, fn) {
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
func pythonMark(b *builder, fn string) bool {
	base, rest, _ := strings.Cut(fn, ".")
	return strings.HasPrefix(b.pyImports[base]+"."+rest, "pytest.mark.")
}
