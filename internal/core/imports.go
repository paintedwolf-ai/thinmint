package core

import (
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// pyNameKind is the three-state meaning of a Python name on a path.
type pyNameKind uint8

const (
	pyUnbound pyNameKind = iota // absent from map means unbound
	pyKnown
	pyUnknown
)

type pyBinding struct {
	kind   pyNameKind
	target string
}

const (
	pyRefFail            = "pytest.fail"
	pyRefRaises          = "pytest.raises"
	pyRefWarns           = "pytest.warns"
	pyRefXfail           = "pytest.mark.xfail"
	pyRefHypothesisGiven = "hypothesis.given"
	pyRefExpectedFailure = "unittest.expectedFailure"
)

var pyMayBeTargets = []string{
	pyRefFail,
	pyRefRaises,
	pyRefWarns,
	pyRefXfail,
	pyRefHypothesisGiven,
	pyRefExpectedFailure,
}

func isPyMayBeTargetOrPrefix(q string) bool {
	for _, t := range pyMayBeTargets {
		if q == t || (len(q) < len(t) && strings.HasPrefix(t, q) && t[len(q)] == '.') {
			return true
		}
	}
	return false
}

var (
	pyBuiltinLen     = pyBinding{kind: pyKnown, target: "builtins.len"}
	pyUnknownBinding = pyBinding{kind: pyUnknown}
)

func joinPyBinding(a, b pyBinding) pyBinding {
	if a.kind == pyUnbound {
		return b
	}
	if b.kind == pyUnbound {
		return a
	}
	if a == b {
		return a
	}
	return pyUnknownBinding
}

// pyEnv holds file-local Python name meanings, tracked names that can hold a
// known binding (shared, never cloned), module-level T410 "may be" bindings
// (shared, never cloned), and same-file TestCase subclasses (shared).
type pyEnv struct {
	names           map[string]pyBinding
	tracked         map[string]bool
	mayBe           map[string][]string
	testCaseClasses map[string]string
}

func newPyEnv() *pyEnv {
	return &pyEnv{
		names:           map[string]pyBinding{"len": pyBuiltinLen},
		tracked:         map[string]bool{"len": true},
		mayBe:           map[string][]string{},
		testCaseClasses: map[string]string{},
	}
}

func (e *pyEnv) clone() *pyEnv {
	return &pyEnv{
		names:           maps.Clone(e.names),
		tracked:         e.tracked,
		mayBe:           e.mayBe,
		testCaseClasses: e.testCaseClasses,
	}
}

func (e *pyEnv) empty() *pyEnv {
	return &pyEnv{
		names:           map[string]pyBinding{},
		tracked:         e.tracked,
		mayBe:           e.mayBe,
		testCaseClasses: e.testCaseClasses,
	}
}

func joinPyEnv(a, b *pyEnv) *pyEnv {
	if a == nil {
		return b
	}
	if b == nil || a == b {
		return a
	}
	out := a.empty()
	for k, va := range a.names {
		if j := joinPyBinding(va, b.names[k]); j.kind != pyUnbound {
			out.names[k] = j
		}
	}
	for k, vb := range b.names {
		if _, ok := a.names[k]; !ok && vb.kind != pyUnbound {
			out.names[k] = vb
		}
	}
	return out
}

func (e *pyEnv) hasBuiltinLen() bool {
	return e != nil && e.names["len"] == pyBuiltinLen
}

func (e *pyEnv) setBinding(name string, b pyBinding) *pyEnv {
	return e.setNames([]string{name}, b)
}

func (e *pyEnv) setNames(names []string, b pyBinding) *pyEnv {
	var out *pyEnv
	for _, name := range names {
		nb := b
		if nb.kind == pyUnknown && !e.tracked[name] {
			nb = pyBinding{}
		}
		if e.names[name] == nb {
			continue
		}
		if out == nil {
			out = e.clone()
		}
		if nb.kind == pyUnbound {
			delete(out.names, name)
		} else {
			out.names[name] = nb
		}
	}
	if out != nil {
		return out
	}
	return e
}

// applyImport returns a cloned pyEnv with the import's bindings applied (or e
// unchanged if the import binds nothing relevant).
func (e *pyEnv) applyImport(n syntax.Node) *pyEnv {
	bindings := pyImportBindings(n)
	if len(bindings) == 0 {
		return e
	}
	out := e.clone()
	for _, b := range bindings {
		out.names[b.local] = pyBinding{kind: pyKnown, target: b.target}
	}
	return out
}

func collectPyEnv(root syntax.Node) *pyEnv {
	env := newPyEnv()
	collectPyTracked(root, env.tracked)
	collectPyMayBe(root, env.mayBe)
	var classes []syntax.Node
	for _, item := range root.All(syntax.PartItems) {
		if item.Kind() == syntax.Class {
			classes = append(classes, item)
		}
		if next := pyFlowStmt(env, item); next != nil {
			env = next
		} else {
			env = env.empty()
		}
	}
	// Fixed-point class inheritance within this file only.
	for changed := true; changed; {
		changed = false
		for _, cls := range classes {
			name := cls.Name()
			if name == "" {
				continue
			}
			if _, ok := env.testCaseClasses[name]; ok {
				continue
			}
			if lib := env.baseTestCaseLib(cls); lib != "" {
				env.testCaseClasses[name] = lib
				changed = true
			}
		}
	}
	return env
}

type pyImportBinding struct {
	local  string
	target string
}

// pyImportBindings extracts the local names bound by a Python import statement
// (single owner used by applyImport, pyBoundNames, pyJoinNestedBindings,
// collectPyTracked, and collectPyMayBe).
func pyImportBindings(n syntax.Node) []pyImportBinding {
	if !n.Valid() || n.Kind() != syntax.Import {
		return nil
	}
	modPath := ""
	if p := n.One(syntax.PartPath); p.Valid() {
		if p.Kind() == syntax.Literal {
			modPath = p.Literal().Value
		} else if p.Kind() == syntax.Name {
			modPath = p.Name()
		}
	}
	form := n.Attr(syntax.AttrForm)
	if form == "whole" {
		if modPath == "" {
			return nil
		}
		alias := ""
		if names := n.All(syntax.PartNames); len(names) > 0 {
			if v := names[0].One(syntax.PartValue); v.Valid() && v.Kind() == syntax.Name {
				alias = v.Name()
			}
		}
		if alias != "" {
			return []pyImportBinding{{local: alias, target: modPath}}
		}
		// `import django.test` binds `django`; `import pytest` binds `pytest`.
		top := modPath
		if i := strings.IndexByte(modPath, '.'); i >= 0 {
			top = modPath[:i]
		}
		return []pyImportBinding{{local: top, target: top}}
	}
	if form == "named" && modPath != "" {
		var out []pyImportBinding
		for _, entry := range n.All(syntax.PartNames) {
			if entry.Kind() != syntax.Entry {
				continue
			}
			orig := entry.One(syntax.PartKey)
			local := entry.One(syntax.PartValue)
			if !local.Valid() || local.Kind() != syntax.Name {
				continue
			}
			if orig.Valid() && orig.Kind() == syntax.Name {
				out = append(out, pyImportBinding{local: local.Name(), target: modPath + "." + orig.Name()})
			} else {
				out = append(out, pyImportBinding{local: local.Name(), target: modPath + "." + local.Name()})
			}
		}
		return out
	}
	return nil
}

// pyBoundNames returns every local name directly bound by node n across all
// Python binding forms: assignments, for targets, except as, with as, imports,
// def, class, parameters, and match bind patterns.
func pyBoundNames(n syntax.Node) []string {
	if !n.Valid() {
		return nil
	}
	var names []string
	var collectTarget func(syntax.Node)
	collectTarget = func(t syntax.Node) {
		if !t.Valid() {
			return
		}
		switch t.Kind() {
		case syntax.Member, syntax.Index, syntax.Type:
			return
		case syntax.Name:
			if t.Name() != "" {
				names = append(names, t.Name())
			}
			return
		case syntax.Entry:
			collectTarget(t.One(syntax.PartValue))
			return
		case syntax.Pattern:
			switch t.Attr(syntax.AttrForm) {
			case "any", "value":
				return
			case "bind":
				if t.Name() != "" {
					names = append(names, t.Name())
				}
			case "type":
				for _, ch := range t.All(syntax.PartParts) {
					collectTarget(ch)
				}
				return
			}
		}
		for _, ch := range t.Children() {
			collectTarget(ch)
		}
	}
	switch n.Kind() {
	case syntax.Binding:
		for _, t := range n.All(syntax.PartTargets) {
			collectTarget(t)
		}
	case syntax.Loop, syntax.Handler, syntax.Parameter:
		collectTarget(n.One(syntax.PartTarget))
	case syntax.Resource:
		for _, item := range n.All(syntax.PartItems) {
			if item.Kind() == syntax.Binding {
				for _, t := range item.All(syntax.PartTargets) {
					collectTarget(t)
				}
			}
		}
	case syntax.Function, syntax.Class:
		if name := n.Name(); name != "" {
			names = append(names, name)
		}
	case syntax.Import:
		for _, b := range pyImportBindings(n) {
			names = append(names, b.local)
		}
	case syntax.Pattern:
		collectTarget(n)
	}
	return names
}

func pyPatternIrrefutable(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Pattern {
		return false
	}
	switch n.Attr(syntax.AttrForm) {
	case "any":
		return true
	case "bind":
		parts := n.All(syntax.PartParts)
		return len(parts) == 0 || pyPatternIrrefutable(parts[0])
	}
	return false
}

// pyFlowStmt computes the name environment after executing n in env.
// It returns nil when every path through n exits via return/raise/break/continue.
func pyFlowStmt(env *pyEnv, n syntax.Node) *pyEnv {
	if env == nil || !n.Valid() {
		return env
	}
	switch n.Kind() {
	case syntax.Exit:
		return nil
	case syntax.Import:
		if n.Attr(syntax.AttrForm) == "wildcard" {
			return env.setBinding("len", pyUnknownBinding)
		}
		return env.applyImport(n)
	case syntax.Binding:
		return pyApplyBinding(env, n, false)
	case syntax.Function, syntax.Class:
		return env.setNames(pyBoundNames(n), pyUnknownBinding)
	case syntax.Block:
		cur := env
		for _, ch := range n.All(syntax.PartItems) {
			cur = pyFlowStmt(cur, ch)
			if cur == nil {
				return nil
			}
		}
		return cur
	case syntax.Branch:
		isMatch := n.One(syntax.PartSubject).Valid()
		var joined *pyEnv
		hasElse := false
		for _, arm := range n.All(syntax.PartArms) {
			armEnv := env
			if isMatch {
				for _, pat := range arm.All(syntax.PartPatterns) {
					armEnv = armEnv.setNames(pyBoundNames(pat), pyUnknownBinding)
				}
			}
			joined = joinPyEnv(joined, pyFlowStmt(armEnv, arm.One(syntax.PartBody)))
			if !arm.One(syntax.PartTest).Valid() {
				if !isMatch || slices.ContainsFunc(arm.All(syntax.PartPatterns), pyPatternIrrefutable) {
					hasElse = true
				}
			}
		}
		if !hasElse {
			joined = joinPyEnv(joined, env)
		}
		return joined
	case syntax.Try:
		tryBody := n.One(syntax.PartBody)
		tryOut := pyFlowStmt(env, tryBody)
		joined := tryOut
		if elseBody := n.One(syntax.PartOtherwise); elseBody.Valid() && tryOut != nil {
			joined = pyFlowStmt(tryOut, elseBody)
		}
		handlerBase := pyJoinNestedBindings(env, tryBody)
		for _, h := range n.All(syntax.PartHandlers) {
			if h.Kind() != syntax.Handler {
				continue
			}
			hEnv := handlerBase.setNames(pyBoundNames(h), pyUnknownBinding)
			joined = joinPyEnv(joined, pyFlowStmt(hEnv, h.One(syntax.PartBody)))
		}
		if fin := n.One(syntax.PartFinally); fin.Valid() && joined != nil {
			joined = pyFlowStmt(joined, fin)
		}
		return joined
	case syntax.Resource:
		before := env.setNames(pyBoundNames(n), pyUnknownBinding)
		return pyJoinNestedBindings(before, n.One(syntax.PartBody))
	case syntax.Loop:
		body := n.One(syntax.PartBody)
		loopOut := pyJoinNestedBindings(env.setNames(pyBoundNames(n), pyUnknownBinding), body)
		if elseBody := n.One(syntax.PartOtherwise); elseBody.Valid() {
			return joinPyEnv(loopOut, pyFlowStmt(loopOut, elseBody))
		}
		return loopOut
	}
	return env
}

func pyApplyBinding(env *pyEnv, n syntax.Node, join bool) *pyEnv {
	apply := func(name string, b pyBinding) *pyEnv {
		if join {
			b = joinPyBinding(env.names[name], b)
		}
		return env.setBinding(name, b)
	}
	targets := n.All(syntax.PartTargets)
	value := n.One(syntax.PartValues)
	if len(targets) == 1 && targets[0].Valid() && targets[0].Kind() == syntax.Name && value.Valid() {
		if value.Kind() == syntax.Literal && value.Attr(syntax.AttrForm) == "null" {
			return apply(targets[0].Name(), pyBinding{})
		}
		if q := env.resolveRef(value); q != "" {
			return apply(targets[0].Name(), pyBinding{kind: pyKnown, target: q})
		}
		return apply(targets[0].Name(), pyUnknownBinding)
	}
	names := pyBoundNames(n)
	if !join {
		return env.setNames(names, pyUnknownBinding)
	}
	var out *pyEnv
	for _, name := range names {
		nb := joinPyBinding(env.names[name], pyUnknownBinding)
		if nb.kind == pyUnknown && !env.tracked[name] {
			nb = pyBinding{}
		}
		if env.names[name] == nb {
			continue
		}
		if out == nil {
			out = env.clone()
		}
		if nb.kind == pyUnbound {
			delete(out.names, name)
		} else {
			out.names[name] = nb
		}
	}
	if out != nil {
		return out
	}
	return env
}

// pyJoinNestedBindings joins env with every binding inside n without descending
// into nested Function/Class/Lambda/Comprehension scopes.
func pyJoinNestedBindings(env *pyEnv, n syntax.Node) *pyEnv {
	if !n.Valid() {
		return env
	}
	switch n.Kind() {
	case syntax.Function, syntax.Class:
		if name := n.Name(); name != "" {
			env = env.setBinding(name, joinPyBinding(env.names[name], pyUnknownBinding))
		}
		return env
	case syntax.Lambda, syntax.Comprehension:
		return env
	case syntax.Import:
		if n.Attr(syntax.AttrForm) == "wildcard" {
			return env.setBinding("len", pyUnknownBinding)
		}
		for _, b := range pyImportBindings(n) {
			env = env.setBinding(b.local, joinPyBinding(env.names[b.local], pyBinding{kind: pyKnown, target: b.target}))
		}
		return env
	case syntax.Binding:
		return pyApplyBinding(env, n, true)
	default:
		env = env.setNames(pyBoundNames(n), pyUnknownBinding)
	}
	switch n.Kind() {
	case syntax.Branch, syntax.Loop, syntax.Try, syntax.Handler, syntax.Resource, syntax.Arm, syntax.Block:
		for _, ch := range n.Children() {
			env = pyJoinNestedBindings(env, ch)
		}
	}
	return env
}

// pyUnbindLocalNames marks every name bound inside a function body as unbound
// on function entry (Python's local scoping rule).
func pyUnbindLocalNames(env *pyEnv, n syntax.Node) *pyEnv {
	if !n.Valid() {
		return env
	}
	if names := pyBoundNames(n); len(names) > 0 {
		env = env.setNames(names, pyBinding{})
	}
	switch n.Kind() {
	case syntax.Function, syntax.Class, syntax.Lambda, syntax.Comprehension:
		return env
	case syntax.Branch, syntax.Loop, syntax.Try, syntax.Handler, syntax.Resource, syntax.Arm, syntax.Block:
		for _, ch := range n.Children() {
			env = pyUnbindLocalNames(env, ch)
		}
	}
	return env
}

func pyNodeBindsName(n syntax.Node, name string) bool {
	return slices.Contains(pyBoundNames(n), name)
}

// collectPyTracked gathers every name that can ever hold a pyKnown binding:
// builtins.len, any name bound by an import in the file, and any single-name
// alias target reachable from them. For all other names pyUnknown and
// pyUnbound give the same answer.
func collectPyTracked(root syntax.Node, tracked map[string]bool) {
	adj := map[string][]string{}
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		switch n.Kind() {
		case syntax.Import:
			for _, b := range pyImportBindings(n) {
				tracked[b.local] = true
			}
			return
		case syntax.Binding:
			targets := n.All(syntax.PartTargets)
			value := n.One(syntax.PartValues)
			if len(targets) == 1 && targets[0].Valid() && targets[0].Kind() == syntax.Name && value.Valid() {
				if srcRoot, _ := pyRefSuffix(value); srcRoot != "" {
					adj[srcRoot] = append(adj[srcRoot], targets[0].Name())
				}
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(root)
	work := make([]string, 0, len(tracked))
	for k := range tracked {
		work = append(work, k)
	}
	for len(work) > 0 {
		cur := work[len(work)-1]
		work = work[:len(work)-1]
		for _, dst := range adj[cur] {
			if !tracked[dst] {
				tracked[dst] = true
				work = append(work, dst)
			}
		}
	}
}

// collectPyMayBe gathers module-level imports and direct aliases matching a
// T410 target (or dotted prefix of one) without flow or rebinding drops, used
// only to keep T410 quiet.
func collectPyMayBe(root syntax.Node, mayBe map[string][]string) {
	add := func(name, target string) {
		if target != "" && isPyMayBeTargetOrPrefix(target) && !slices.Contains(mayBe[name], target) {
			mayBe[name] = append(mayBe[name], target)
		}
	}
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() {
			return
		}
		switch n.Kind() {
		case syntax.Function, syntax.Class, syntax.Lambda, syntax.Comprehension:
			return
		case syntax.Import:
			for _, b := range pyImportBindings(n) {
				add(b.local, b.target)
			}
			return
		case syntax.Binding:
			targets := n.All(syntax.PartTargets)
			value := n.One(syntax.PartValues)
			if len(targets) == 1 && targets[0].Valid() && targets[0].Kind() == syntax.Name && value.Valid() {
				if root, suffix := pyRefSuffix(value); root != "" {
					for _, base := range mayBe[root] {
						add(targets[0].Name(), base+suffix)
					}
				}
			}
			return
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(root)
}

func pyRefSuffix(n syntax.Node) (string, string) {
	var parts []string
	cur := n
	for cur.Valid() && cur.Kind() == syntax.Member {
		nameNode := cur.One(syntax.PartName)
		if !nameNode.Valid() {
			return "", ""
		}
		parts = append(parts, nameNode.Name())
		cur = cur.One(syntax.PartObject)
	}
	if !cur.Valid() || cur.Kind() != syntax.Name {
		return "", ""
	}
	slices.Reverse(parts)
	if len(parts) == 0 {
		return cur.Name(), ""
	}
	return cur.Name(), "." + strings.Join(parts, ".")
}

func (e *pyEnv) matchesRef(n syntax.Node, allowMayBe bool, fn func(string) bool) bool {
	root, suffix := pyRefSuffix(n)
	if root == "" {
		return false
	}
	if b := e.names[root]; b.kind == pyKnown && fn(b.target+suffix) {
		return true
	}
	if allowMayBe {
		for _, base := range e.mayBe[root] {
			if fn(base + suffix) {
				return true
			}
		}
	}
	return false
}

// resolveRef turns a Name or Member chain into a canonical dotted name using
// file-local imports and aliases. Returns "" if the root is not recognized.
func (e *pyEnv) resolveRef(n syntax.Node) string {
	root, suffix := pyRefSuffix(n)
	if root == "" {
		return ""
	}
	if b := e.names[root]; b.kind == pyKnown {
		return b.target + suffix
	}
	return ""
}

func (e *pyEnv) baseTestCaseLib(cls syntax.Node) string {
	for _, base := range cls.All(syntax.PartBases) {
		if base.Kind() != syntax.Type {
			continue
		}
		nameNode := base.One(syntax.PartName)
		if !nameNode.Valid() {
			continue
		}
		if nameNode.Kind() == syntax.Name {
			if lib, ok := e.testCaseClasses[nameNode.Name()]; ok {
				return lib
			}
		}
		q := e.resolveRef(nameNode)
		switch q {
		case "unittest.TestCase", "unittest.case.TestCase", "unittest.IsolatedAsyncioTestCase", "unittest.async_case.IsolatedAsyncioTestCase":
			return "unittest"
		case "django.test.TestCase", "django.test.SimpleTestCase", "django.test.TransactionTestCase", "django.test.LiveServerTestCase",
			"django.test.testcases.TestCase", "django.test.testcases.SimpleTestCase", "django.test.testcases.TransactionTestCase":
			return "django.test"
		}
	}
	return ""
}

// expectedErrorBlockLib returns the library name if call is a recognized
// expected-error context manager call inside the current class (or module).
func (e *pyEnv) expectedErrorBlockLib(call syntax.Node, classLib string) string {
	return e.expectedErrorCallLib(call, classLib, false, false)
}

func (e *pyEnv) expectedErrorCallLib(call syntax.Node, classLib string, includeWarnsAndLogs, allowMayBe bool) string {
	if !call.Valid() || call.Kind() != syntax.Call {
		return ""
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return ""
	}
	if e.matchesRef(callee, allowMayBe, func(q string) bool {
		return q == pyRefRaises || (includeWarnsAndLogs && q == pyRefWarns)
	}) {
		return "pytest"
	}
	if classLib != "" && callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == "self" && name.Valid() {
			switch name.Name() {
			case "assertRaises", "assertRaisesRegex":
				return classLib
			case "assertRaisesMessage":
				if classLib == "django.test" {
					return classLib
				}
			case "assertWarns", "assertWarnsRegex", "assertLogs":
				if includeWarnsAndLogs {
					return classLib
				}
			}
		}
	}
	return ""
}

// isUnittestAssertCall reports whether call is self.assert* inside a known TestCase.
func isUnittestAssertCall(call syntax.Node, classLib string) bool {
	if classLib == "" || !call.Valid() || call.Kind() != syntax.Call {
		return false
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return false
	}
	obj := callee.One(syntax.PartObject)
	name := callee.One(syntax.PartName)
	return obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == "self" &&
		name.Valid() && strings.HasPrefix(name.Name(), "assert")
}
