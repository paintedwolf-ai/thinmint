package core

import (
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// pyEnv holds file-local Python import bindings, direct aliases, and known
// unittest/django TestCase subclasses declared in the same file.
type pyEnv struct {
	// moduleAliases maps a local name to a full module path (e.g. "pt" -> "pytest").
	moduleAliases map[string]string
	// symbolAliases maps a local name to a qualified symbol (e.g. "r" -> "pytest.raises").
	symbolAliases map[string]string
	// testCaseClasses maps a class name declared in this file to its recognized library
	// ("unittest" or "django.test").
	testCaseClasses map[string]string
}

func newPyEnv() *pyEnv {
	return &pyEnv{
		moduleAliases:   map[string]string{},
		symbolAliases:   map[string]string{"len": "builtins.len"},
		testCaseClasses: map[string]string{},
	}
}

func (e *pyEnv) clone() *pyEnv {
	return &pyEnv{
		moduleAliases:   maps.Clone(e.moduleAliases),
		symbolAliases:   maps.Clone(e.symbolAliases),
		testCaseClasses: e.testCaseClasses,
	}
}

func (e *pyEnv) empty() *pyEnv {
	return &pyEnv{
		moduleAliases:   map[string]string{},
		symbolAliases:   map[string]string{},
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
	for k, v := range a.moduleAliases {
		if b.moduleAliases[k] == v {
			out.moduleAliases[k] = v
		}
	}
	for k, v := range a.symbolAliases {
		if b.symbolAliases[k] == v {
			out.symbolAliases[k] = v
		}
	}
	return out
}

func (e *pyEnv) hasBuiltinLen() bool {
	return e != nil && e.symbolAliases["len"] == "builtins.len"
}

// dropNamesIfPresent returns e unchanged when no name is currently bound in e;
// otherwise it clones e and deletes those names.
func (e *pyEnv) dropNamesIfPresent(names []string) *pyEnv {
	var out *pyEnv
	for _, name := range names {
		_, inMod := e.moduleAliases[name]
		_, inSym := e.symbolAliases[name]
		if !inMod && !inSym {
			continue
		}
		if out == nil {
			out = e.clone()
		}
		delete(out.moduleAliases, name)
		delete(out.symbolAliases, name)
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
		delete(out.moduleAliases, b.local)
		delete(out.symbolAliases, b.local)
		if b.module {
			out.moduleAliases[b.local] = b.target
		} else {
			out.symbolAliases[b.local] = b.target
		}
	}
	return out
}

func collectPyEnv(root syntax.Node) *pyEnv {
	env := newPyEnv()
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
	module bool
}

// pyImportBindings extracts the local names bound by a Python import statement
// (single owner used by applyImport, pyBoundNames, and optional import flow).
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
			return []pyImportBinding{{local: alias, target: modPath, module: true}}
		}
		// `import django.test` binds `django`; `import pytest` binds `pytest`.
		top := modPath
		if i := strings.IndexByte(modPath, '.'); i >= 0 {
			top = modPath[:i]
		}
		return []pyImportBinding{{local: top, target: top, module: true}}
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
			return env.dropNamesIfPresent([]string{"len"})
		}
		return env.applyImport(n)
	case syntax.Binding:
		target := n.One(syntax.PartTargets)
		value := n.One(syntax.PartValues)
		out := env.dropNamesIfPresent(pyBoundNames(n))
		if len(n.All(syntax.PartTargets)) == 1 && target.Valid() && target.Kind() == syntax.Name && value.Valid() {
			if q := env.resolveRef(value); q != "" {
				if out == env {
					out = env.clone()
				}
				out.symbolAliases[target.Name()] = q
			}
		}
		return out
	case syntax.Function, syntax.Class:
		return env.dropNamesIfPresent(pyBoundNames(n))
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
					armEnv = armEnv.dropNamesIfPresent(pyBoundNames(pat))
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
		handlerBase := pyDropNestedBindings(env, tryBody)
		handlers := n.All(syntax.PartHandlers)
		for _, h := range handlers {
			if h.Kind() != syntax.Handler {
				continue
			}
			hEnv := handlerBase.dropNamesIfPresent(pyBoundNames(h))
			joined = joinPyEnv(joined, pyFlowStmt(hEnv, h.One(syntax.PartBody)))
		}
		if !n.One(syntax.PartOtherwise).Valid() {
			joined = pyApplyOptionalImports(env, tryOut, joined, n, tryBody, handlers)
		}
		if fin := n.One(syntax.PartFinally); fin.Valid() && joined != nil {
			joined = pyFlowStmt(joined, fin)
		}
		return joined
	case syntax.Resource:
		before := env.dropNamesIfPresent(pyBoundNames(n))
		body := n.One(syntax.PartBody)
		return joinPyEnv(before, pyDropNestedBindings(before, body))
	case syntax.Loop:
		body := n.One(syntax.PartBody)
		loopOut := pyDropNestedBindings(env.dropNamesIfPresent(pyBoundNames(n)), body)
		if elseBody := n.One(syntax.PartOtherwise); elseBody.Valid() {
			return joinPyEnv(loopOut, pyFlowStmt(loopOut, elseBody))
		}
		return loopOut
	}
	return env
}

// pyDropNestedBindings drops names bound anywhere inside compound statements
// without descending into nested Function/Class/Lambda/Comprehension scopes.
func pyDropNestedBindings(env *pyEnv, n syntax.Node) *pyEnv {
	if !n.Valid() {
		return env
	}
	if names := pyBoundNames(n); len(names) > 0 {
		env = env.dropNamesIfPresent(names)
	}
	switch n.Kind() {
	case syntax.Function, syntax.Class, syntax.Lambda, syntax.Comprehension:
		return env
	case syntax.Branch, syntax.Loop, syntax.Try, syntax.Handler, syntax.Resource, syntax.Arm, syntax.Block:
		for _, ch := range n.Children() {
			env = pyDropNestedBindings(env, ch)
		}
	}
	return env
}

// pyApplyOptionalImports preserves names imported in a try body when every
// except handler catches only ImportError or ModuleNotFoundError (or a tuple
// of both), either leaves the name alone or assigns it None, and the enclosing
// module or function did not bind the name before the try statement.
func pyApplyOptionalImports(before, tryOut, joined *pyEnv, tryNode, tryBody syntax.Node, handlers []syntax.Node) *pyEnv {
	if len(handlers) == 0 || tryOut == nil || !tryBody.Valid() {
		return joined
	}
	for _, h := range handlers {
		if !pyIsImportErrorHandler(h) {
			return joined
		}
	}
	var kept []pyImportBinding
	for _, stmt := range tryBody.All(syntax.PartItems) {
		for _, b := range pyImportBindings(stmt) {
			if b.module {
				if tryOut.moduleAliases[b.local] != b.target {
					continue
				}
			} else if tryOut.symbolAliases[b.local] != b.target {
				continue
			}
			if pyHandlersKeepImport(handlers, b.local) && !pyBoundBeforeTry(tryNode, b.local) {
				kept = append(kept, b)
			}
		}
	}
	if len(kept) == 0 {
		return joined
	}
	var out *pyEnv
	if joined == nil {
		out = before.empty()
	} else {
		out = joined.clone()
	}
	for _, b := range kept {
		delete(out.moduleAliases, b.local)
		delete(out.symbolAliases, b.local)
		if b.module {
			out.moduleAliases[b.local] = b.target
		} else {
			out.symbolAliases[b.local] = b.target
		}
	}
	return out
}

func pyIsImportErrorHandler(h syntax.Node) bool {
	if !h.Valid() || h.Kind() != syntax.Handler {
		return false
	}
	types := h.All(syntax.PartTypes)
	if len(types) == 0 {
		return false
	}
	for _, t := range types {
		if t.Kind() != syntax.Name || (t.Name() != "ImportError" && t.Name() != "ModuleNotFoundError") {
			return false
		}
	}
	return true
}

func pyHandlersKeepImport(handlers []syntax.Node, name string) bool {
	for _, h := range handlers {
		if pyNodeBindsName(h, name) {
			return false
		}
		hBody := h.One(syntax.PartBody)
		if !hBody.Valid() {
			continue
		}
		for _, stmt := range hBody.All(syntax.PartItems) {
			if pyIsAssignNone(stmt, name) {
				continue
			}
			if pyNodeAssignsName(stmt, name) {
				return false
			}
		}
	}
	return true
}

func pyIsAssignNone(n syntax.Node, name string) bool {
	if !n.Valid() || n.Kind() != syntax.Binding {
		return false
	}
	targets := n.All(syntax.PartTargets)
	if len(targets) != 1 || !targets[0].Valid() || targets[0].Kind() != syntax.Name || targets[0].Name() != name {
		return false
	}
	v := n.One(syntax.PartValues)
	return v.Valid() && v.Kind() == syntax.Literal && v.Attr(syntax.AttrForm) == "null"
}

func pyBoundBeforeTry(tryNode syntax.Node, name string) bool {
	cur := tryNode
	for cur.Valid() {
		p := cur.Parent()
		if !p.Valid() {
			return false
		}
		for _, prev := range p.All(syntax.PartItems) {
			if prev == cur {
				break
			}
			if pyNodeAssignsName(prev, name) {
				return true
			}
		}
		if (p.Kind() == syntax.Loop || p.Kind() == syntax.Handler) && pyNodeBindsName(p, name) {
			return true
		}
		if p.Kind() == syntax.Function {
			for _, param := range p.All(syntax.PartParameters) {
				if pyNodeBindsName(param, name) {
					return true
				}
			}
			return false
		}
		cur = p
	}
	return false
}

func pyNodeBindsName(n syntax.Node, name string) bool {
	return slices.Contains(pyBoundNames(n), name)
}

// resolveRef turns a Name or Member chain into a canonical dotted name using
// file-local imports and aliases. Returns "" if the root is not recognized.
func (e *pyEnv) resolveRef(n syntax.Node) string {
	var parts []string
	cur := n
	for cur.Valid() && cur.Kind() == syntax.Member {
		nameNode := cur.One(syntax.PartName)
		if !nameNode.Valid() {
			return ""
		}
		parts = append(parts, nameNode.Name())
		cur = cur.One(syntax.PartObject)
	}
	if !cur.Valid() || cur.Kind() != syntax.Name {
		return ""
	}
	root := cur.Name()
	// Reverse parts to be left-to-right.
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	var base string
	if sym, ok := e.symbolAliases[root]; ok {
		base = sym
	} else if mod, ok := e.moduleAliases[root]; ok {
		base = mod
	} else {
		return ""
	}
	if len(parts) == 0 {
		return base
	}
	return base + "." + strings.Join(parts, ".")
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
	return e.expectedErrorCallLib(call, classLib, false)
}

func (e *pyEnv) expectedErrorCallLib(call syntax.Node, classLib string, includeWarnsAndLogs bool) string {
	if !call.Valid() || call.Kind() != syntax.Call {
		return ""
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return ""
	}
	ref := e.resolveRef(callee)
	if ref == "pytest.raises" || (includeWarnsAndLogs && ref == "pytest.warns") {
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
