package graph

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Resolve explicit module imports. A second conflicting definition makes a
// module binding ambiguous even if the first import looked familiar.
func (s source) pythonImports(root *node) map[string]string {
	names := map[string]string{}
	bind := func(key, target string) {
		if prev, seen := names[key]; seen && prev != target {
			target = ""
		}
		names[key] = target
	}
	for _, stmt := range children(root) {
		switch kind(stmt) {
		case "import_statement", "import_from_statement":
			mod := s.text(field(stmt, "module_name"))
			for i := uint(0); i < stmt.ChildCount(); i++ {
				if stmt.FieldNameForChild(uint32(i)) != "name" {
					continue
				}
				v := stmt.Child(i)
				name, alias := s.text(v), s.text(field(v, "alias"))
				if kind(v) == "aliased_import" {
					name = s.text(field(v, "name"))
				}
				if alias == "" {
					alias = name
					if mod == "" {
						alias, _, _ = strings.Cut(name, ".")
						name = alias
					}
				}
				if mod != "" {
					if strings.HasSuffix(mod, ".") {
						name = mod + name
					} else {
						name = mod + "." + name
					}
				}
				bind(alias, name)
			}
		case "function_definition", "class_definition":
			bind(s.text(field(stmt, "name")), "")
		case "decorated_definition":
			if def := field(stmt, "definition"); def != nil {
				bind(s.text(field(def, "name")), "")
			}
		case "expression_statement":
			if a := stmt.NamedChild(0); kind(a) == "assignment" {
				for _, v := range unpack(field(a, "left")) {
					bind(s.text(v), "")
				}
			}
		}
	}
	return names
}

// pythonImportLookup resolves a canonical dotted Python target against
// import-bound framework tables, trying longest module prefix first.
func pythonImportLookup(set *fw.Set, target string) (fw.Entry, bool) {
	if set == nil {
		return fw.Entry{}, false
	}
	for i := len(target) - 1; i >= 0; i-- {
		if target[i] != '.' {
			continue
		}
		t, _, ok := set.Bound("py", fw.Import, target[:i])
		if !ok {
			continue
		}
		if e, listed := t.Names[target[i+1:]]; listed {
			return e, true
		}
	}
	return fw.Entry{}, false
}

// pythonImportEntry resolves a function-body name through the current file's
// unshadowed imports.
func (b *builder) pythonImportEntry(name string) (fw.Entry, bool) {
	base, suffix, _ := strings.Cut(name, ".")
	target := b.pyImports[base]
	if target == "" || b.shadow[base] {
		return fw.Entry{}, false
	}
	if suffix != "" {
		target += "." + suffix
	}
	return pythonImportLookup(b.fw, target)
}

// pythonDecoratorEntry resolves a module-scope decorator name through the
// file's imports (function-local shadows do not apply to decorators).
func (b *builder) pythonDecoratorEntry(name string) (fw.Entry, bool) {
	base, suffix, _ := strings.Cut(name, ".")
	target := b.pyImports[base]
	if target == "" {
		return fw.Entry{}, false
	}
	if suffix != "" {
		target += "." + suffix
	}
	return pythonImportLookup(b.fw, target)
}

func contextEffect(e fw.Entry) string {
	if e.Effect == fw.ExpectedFailure || e.Context == fw.ExpectedFailure {
		return fw.ExpectedFailure
	}
	if e.Effect == fw.ScopedState || e.Context == fw.ScopedState {
		return fw.ScopedState
	}
	return ""
}

// pythonContextEffect classifies a Python with-item manager expression.
// Returns (effect, deferredFn). When the name is an unshadowed import not
// directly matching a framework table, returns ("deferred", fn) so Lowerer can
// follow tracked re-exports across files.
func (b *builder) pythonContextEffect(u *unit, expr *node) (string, string) {
	if kind(expr) != "call" {
		return "", ""
	}
	fn := b.text(field(expr, "function"))
	if fn == "" {
		return "", ""
	}
	if e, ok := b.pythonImportEntry(fn); ok {
		return contextEffect(e), ""
	}
	base, method, hasDot := strings.Cut(fn, ".")
	if !hasDot {
		if !b.shadow[fn] {
			if _, imported := b.pyImports[fn]; !imported {
				if t, _, ok := b.fw.Bound("py", fw.Global, fn); ok {
					if e, listed := t.Names[fn]; listed {
						return contextEffect(e), ""
					}
				}
			}
		}
	} else {
		receiverOK := false
		switch base {
		case "self":
			receiverOK = !b.pyAssigned["self"]
		case "monkeypatch":
			receiverOK = slices.Contains(u.params, "monkeypatch") && !b.pyAssigned["monkeypatch"]
		}
		if receiverOK {
			if t, _, ok := b.fw.Bound("py", fw.Receiver, base); ok {
				if e, listed := t.Names[method]; listed {
					return contextEffect(e), ""
				}
			}
		}
	}
	if !b.shadow[base] && b.pyImports[base] != "" {
		return "deferred", fn
	}
	return "", ""
}

// pythonImportEntry follows explicit imports and bounded re-exports across
// tracked Python modules to resolve a framework table entry.
func (p *program) pythonImportEntry(filePath, name string) (fw.Entry, bool) {
	curFile := filePath
	sym, tail, _ := strings.Cut(name, ".")
	visited := map[string]bool{}
	for range 8 {
		visitKey := curFile + "\x00" + sym
		if visited[visitKey] {
			return fw.Entry{}, false
		}
		visited[visitKey] = true
		target := p.files[curFile].pyImports[sym]
		if target == "" {
			return fw.Entry{}, false
		}
		full := target
		if tail != "" {
			full += "." + tail
		}
		if e, ok := pythonImportLookup(p.fw, full); ok {
			return e, true
		}
		nextFile, nextSym, nextTail, ok := p.resolvePythonReexport(curFile, full)
		if !ok {
			return fw.Entry{}, false
		}
		curFile, sym, tail = nextFile, nextSym, nextTail
	}
	return fw.Entry{}, false
}

func (p *program) resolvePythonReexport(curFile, full string) (string, string, string, bool) {
	tryFile := func(cand string) bool {
		_, ok := p.files[cand]
		return ok
	}
	if strings.HasPrefix(full, ".") {
		dots := 0
		for dots < len(full) && full[dots] == '.' {
			dots++
		}
		baseDir := filepath.Dir(curFile)
		for i := 1; i < dots; i++ {
			baseDir = filepath.Dir(baseDir)
		}
		rest := full[dots:]
		for i := len(rest) - 1; i >= 0; i-- {
			if rest[i] != '.' {
				continue
			}
			modPath := strings.ReplaceAll(rest[:i], ".", "/")
			symPart := rest[i+1:]
			for _, cand := range []string{
				filepath.ToSlash(filepath.Clean(filepath.Join(baseDir, modPath+".py"))),
				filepath.ToSlash(filepath.Clean(filepath.Join(baseDir, modPath, "__init__.py"))),
			} {
				if tryFile(cand) {
					nextSym, nextTail, _ := strings.Cut(symPart, ".")
					return cand, nextSym, nextTail, true
				}
			}
		}
		if rest != "" {
			cand := filepath.ToSlash(filepath.Clean(filepath.Join(baseDir, "__init__.py")))
			if tryFile(cand) {
				nextSym, nextTail, _ := strings.Cut(rest, ".")
				return cand, nextSym, nextTail, true
			}
		}
		return "", "", "", false
	}
	dir := filepath.Dir(curFile)
	for i := len(full) - 1; i >= 0; i-- {
		if full[i] != '.' {
			continue
		}
		modPath := strings.ReplaceAll(full[:i], ".", "/")
		symPart := full[i+1:]
		for _, cand := range []string{
			filepath.ToSlash(filepath.Clean(modPath + ".py")),
			filepath.ToSlash(filepath.Clean(modPath + "/__init__.py")),
			filepath.ToSlash(filepath.Clean(filepath.Join(dir, modPath+".py"))),
			filepath.ToSlash(filepath.Clean(filepath.Join(dir, modPath, "__init__.py"))),
			filepath.ToSlash(filepath.Clean("src/" + modPath + ".py")),
			filepath.ToSlash(filepath.Clean("src/" + modPath + "/__init__.py")),
		} {
			if tryFile(cand) {
				nextSym, nextTail, _ := strings.Cut(symPart, ".")
				return cand, nextSym, nextTail, true
			}
		}
	}
	return "", "", "", false
}

func leadingPositional(args []*node) int {
	n := 0
	for _, arg := range args {
		switch kind(arg) {
		case "keyword_argument", "list_splat", "dictionary_splat", "spread_element":
			return n
		}
		n++
	}
	return n
}

// applyReexport lowers a re-exported Python check entry using the deferred
// eval event's pre-lowered terms.
func applyReexport(e fw.Entry, ev event) (out event) {
	defer func() {
		if out.op == "check" && e.FailureMode == fw.FailureThrow {
			out.throws = true
		}
	}()
	x := event{op: "check", at: ev.at, name: "condition", expr: ev.expr}
	if len(ev.args) == 0 {
		return x
	}
	args := ev.args[0].args
	if len(args) == 0 || e.Kind == "" || e.Kind == "condition" {
		return x
	}
	if e.Kind == "predicate" {
		if len(ev.other) == 1 {
			c := ev.other[0]
			c.at = ev.at
			if c.expr == "" {
				c.expr = ev.expr
			}
			return c
		}
		return x
	}
	need := 0
	actualIdx, expectedIdx := -1, -1
	for i, r := range e.Roles {
		switch r {
		case fw.Actual:
			actualIdx, need = i, i+1
		case fw.Expected:
			expectedIdx, need = i, i+1
		}
	}
	if len(args) < need {
		if e.Short == "unknown" {
			return event{op: "unknown", at: ev.at, name: "unmodeled assertion"}
		}
		return x
	}
	if e.Positional {
		posCount, err := strconv.Atoi(ev.variant)
		if err != nil || posCount < need {
			return x
		}
	}
	x.name = e.Kind
	switch {
	case e.Rest:
		x.args = args
	case actualIdx >= 0:
		x.args = []term{args[actualIdx]}
		if expectedIdx >= 0 {
			x.args = append(x.args, args[expectedIdx])
		} else if e.Literal != "" {
			null := term{kind: "null", at: args[actualIdx].at}
			if e.Literal == "undefined" {
				null.raw = "undefined"
			}
			x.args = append(x.args, null)
		}
	}
	x.variant = e.Variant
	if x.name == "not_equal" || x.name == "nonidentity" {
		x.nullExclusion()
	}
	return x
}

func (b *builder) lowerWith(u *unit, n *node, at Span, sub func(*node) []event) []event {
	bodyNode := field(n, "body")
	if n.NamedChildCount() < 2 || kind(n.NamedChild(0)) != "with_clause" {
		return append([]event{{op: "unknown", at: at, name: "context manager"}}, sub(bodyNode)...)
	}
	items := children(n.NamedChild(0))
	if len(items) == 0 {
		return append([]event{{op: "unknown", at: at, name: "context manager"}}, sub(bodyNode)...)
	}
	type withItemInfo struct {
		mgr      *node
		alias    *node
		effect   string
		deferred string
	}
	infos := make([]withItemInfo, 0, len(items))
	var asBindings []event
	hasDeferred := false
	expectedCount := 0
	unknownCount := 0
	firstExpectedExpr := ""
	for _, item := range items {
		val := field(item, "value")
		if val == nil && item.NamedChildCount() > 0 {
			val = item.NamedChild(0)
		}
		mgr := val
		var alias *node
		if kind(val) == "as_pattern" {
			mgr = val.NamedChild(0)
			alias = field(val, "alias")
			if kind(alias) == "as_pattern_target" && alias.NamedChildCount() == 1 {
				alias = alias.NamedChild(0)
			}
		}
		eff, deferredFn := b.pythonContextEffect(u, mgr)
		infos = append(infos, withItemInfo{mgr: mgr, alias: alias, effect: eff, deferred: deferredFn})
		switch eff {
		case "deferred":
			hasDeferred = true
			if firstExpectedExpr == "" {
				firstExpectedExpr = b.text(mgr)
			}
		case fw.ExpectedFailure:
			expectedCount++
			if firstExpectedExpr == "" {
				firstExpectedExpr = b.text(mgr)
			}
		case fw.ScopedState:
		default:
			unknownCount++
		}
		if alias != nil {
			lhsNodes := unpack(alias)
			allID := len(lhsNodes) > 0
			var names []string
			for _, lhs := range lhsNodes {
				if kind(lhs) != "identifier" {
					allID = false
					break
				}
				names = append(names, b.text(lhs))
			}
			if allID {
				asBindings = append(asBindings, event{op: "bind", at: b.span(alias), names: names, args: []term{b.term(mgr, 0)}})
			} else {
				asBindings = append(asBindings, event{op: "write", at: b.span(alias), args: []term{b.term(alias, 0), b.term(mgr, 0)}})
			}
		} else if eff == fw.ScopedState && mgr != nil {
			fn := b.text(field(mgr, "function"))
			if fn == "patch" || strings.HasSuffix(fn, ".patch") || strings.HasSuffix(fn, "patch.object") {
				asBindings = append(asBindings, event{op: "eval", at: b.span(mgr), args: []term{b.term(mgr, 0)}})
			}
		}
	}
	if expectedCount > 0 {
		prevEF := b.inExpectedFailure
		b.inExpectedFailure = true
		defer func() { b.inExpectedFailure = prevEF }()
	}
	var singleCall *node
	if stmts := statements(bodyNode); len(stmts) == 1 && kind(stmts[0]) == "expression_statement" && stmts[0].NamedChildCount() == 1 && kind(stmts[0].NamedChild(0)) == "call" {
		singleCall = stmts[0].NamedChild(0)
	}
	if hasDeferred {
		w := event{op: "with", at: at, expr: firstExpectedExpr, cleanup: asBindings, body: sub(bodyNode)}
		for _, info := range infos {
			if info.effect == "deferred" {
				w.names = append(w.names, "call:"+info.deferred)
			} else {
				w.names = append(w.names, info.effect)
			}
		}
		if singleCall != nil {
			if len(infos) == 1 && infos[0].alias == nil && b.isBroadExceptionCall(infos[0].mgr) {
				c := b.failureExit(singleCall)
				c.at = at
				c.expr = b.text(n)
				w.other = []event{c}
			} else {
				w.other = []event{{op: "check", at: at, name: "throws", expr: firstExpectedExpr, args: []term{b.term(singleCall, 0)}}}
			}
		}
		return []event{w}
	}
	if unknownCount > 0 || expectedCount > 1 {
		var out []event
		if expectedCount > 0 {
			out = append(out, event{op: "check", at: at, name: "throws", expr: firstExpectedExpr})
		}
		out = append(out, event{op: "unknown", at: at, name: "context manager"})
		return append(out, sub(bodyNode)...)
	}
	if expectedCount == 0 {
		return append(asBindings, sub(bodyNode)...)
	}
	// Exactly one expected_failure manager (plus zero or more scoped_state).
	status := rootFailureFalse
	var aliasName string
	var expectedType string
	for _, info := range infos {
		if info.effect == fw.ExpectedFailure {
			status = (pythonExpectedFailure{b}).pythonExpectedFailureStatus(info.mgr)
			if args := children(field(info.mgr, "arguments")); len(args) > 0 && kind(args[0]) != "keyword_argument" {
				if builtin, _, ok := (pythonExpectedFailure{b}).pythonBuiltinIdentity(args[0]); ok {
					expectedType = builtin
				}
			}
			if info.alias != nil && kind(info.alias) == "identifier" {
				aliasName = b.text(info.alias)
			}
			break
		}
	}
	var aliasNames []string
	if aliasName != "" {
		aliasNames = []string{aliasName}
	}
	failureVariant := ""
	switch status {
	case rootFailureTrue:
		failureVariant = "root_failure"
	case rootFailureUnknown:
		failureVariant = "unknown_failure"
	}
	if len(infos) == 1 && infos[0].alias == nil && singleCall != nil && b.isBroadExceptionCall(infos[0].mgr) {
		c := b.failureExit(singleCall)
		c.at = at
		c.expr = b.text(n)
		return []event{{op: "region", expr: "expected_failure", at: at, body: []event{c}}}
	}
	if singleCall != nil {
		c := event{op: "check", at: at, name: "throws", expr: firstExpectedExpr, variant: failureVariant, names: aliasNames, args: []term{b.term(singleCall, 0)}}
		return append(asBindings, event{op: "region", expr: "expected_failure", at: at, body: []event{c}})
	}
	bodyEvents := sub(bodyNode)
	for _, info := range infos {
		if info.effect == fw.ExpectedFailure && (pythonExpectedFailure{b}).pythonRaisesExcludesAssertionError(info.mgr) {
			bodyEvents = markPostCallIdle(bodyEvents)
			break
		}
	}
	return append(asBindings, event{op: "with_expected", at: at, name: expectedType, expr: firstExpectedExpr, variant: failureVariant, names: aliasNames, body: bodyEvents})
}

// A passing Python chain requires each adjacent comparison to succeed.
// Bind the middle expression only once, even if it is an impure call.
func (s source) comparisonChain(n *node) (event, bool) {
	if kind(n) != "comparison_operator" || n.ChildCount() < 5 || n.ChildCount()%2 == 0 || n.ChildCount() > 65 {
		return event{}, false
	}
	e := event{op: "check", name: "chain"}
	for i := uint(0); i < n.ChildCount(); i++ {
		v := n.Child(i)
		if i%2 == 0 {
			e.args = append(e.args, s.term(v, 0))
			continue
		}
		op := map[string]string{"<": "lt", "<=": "le", ">": "gt", ">=": "ge", "==": "equal", "!=": "not_equal"}[s.text(v)]
		if op == "" {
			return event{}, false
		}
		e.names = append(e.names, op)
	}
	return e, true
}
func (f *frame) chainedChecks(e event) {
	left := f.resolve(e.args[0])
	for i, name := range e.names {
		right := f.resolve(e.args[i+1])
		pair := e
		pair.args = e.args[i : i+2]
		pair.name = name
		(checkRecorder{f}).recordCheck(pair, []*Value{left, right})
		left = right
	}
}

// Function-local bindings shadow module imports for the entire function,
// including references before an assignment. Ignore nested scopes.
func (b *builder) pythonLocals(body *node) {
	mark := func(name string) {
		if name == "" {
			return
		}
		b.shadow[name] = true
		b.pyAssigned[name] = true
	}
	traverse(body, func(n *node) bool {
		switch kind(n) {
		case "function_definition", "class_definition":
			mark(b.text(field(n, "name")))
			return false
		case "lambda":
			return false
		case "assignment", "augmented_assignment", "for_statement", "named_expression":
			lhs := field(n, "left")
			if lhs == nil {
				lhs = field(n, "name")
			}
			for _, v := range unpack(lhs) {
				mark(b.text(v))
			}
		case "import_statement", "import_from_statement":
			for i := uint(0); i < n.ChildCount(); i++ {
				if n.FieldNameForChild(uint32(i)) != "name" {
					continue
				}
				item := n.Child(i)
				if alias := field(item, "alias"); alias != nil {
					item = alias
				}
				base, _, _ := strings.Cut(b.text(item), ".")
				mark(base)
			}
			return false
		case "as_pattern":
			alias := field(n, "alias")
			if kind(alias) == "as_pattern_target" && alias.NamedChildCount() == 1 {
				alias = alias.NamedChild(0)
			}
			for _, v := range unpack(alias) {
				mark(b.text(v))
			}
		}
		return true
	})
}
