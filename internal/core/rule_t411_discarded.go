package core

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// T411 (Discarded check) finds check expressions whose value is thrown away
// as a standalone statement:
//
//	def test_length():
//	    items = get_items()
//	    len(items) > 0
//
// Also flags `expect(compute());` in JS/TS, `reflect.DeepEqual(a, b)` in Go,
// and `matches!(val, Some(_));` in Rust.
// Quiet when the result is assigned/returned/asserted, when Go passes cmp
// options, for Chai property assertions, for Testing Library throwing queries,
// or in JS/TS/TSX when expect(...) directly calls a same-file helper function.
var ruleT411 = coreRule{
	id:     "T411",
	title:  "Discarded check",
	risk:   "The check result is discarded, so its value is never checked.",
	advice: "Assert the result or complete the matcher chain.",
	match: func(c *Check) (bool, string) {
		if !c.DiscardedCheck {
			return false, ""
		}
		return true, c.DiscardedReason
	},
}

func newDiscardedCheck(tree *syntax.Tree, fnName string, span syntax.Span, lib, lang, reason string) Check {
	return Check{
		Path:            tree.Path(),
		Function:        fnName,
		Span:            span,
		Text:            tree.Source(span),
		Library:         lib,
		Language:        lang,
		DiscardedCheck:  true,
		DiscardedReason: reason,
	}
}

var jestCallableMatchers = map[string]bool{
	"toBe":                     true,
	"toEqual":                  true,
	"toStrictEqual":            true,
	"toBeTruthy":               true,
	"toBeFalsy":                true,
	"toBeNull":                 true,
	"toBeUndefined":            true,
	"toBeDefined":              true,
	"toBeNaN":                  true,
	"toBeGreaterThan":          true,
	"toBeGreaterThanOrEqual":   true,
	"toBeLessThan":             true,
	"toBeLessThanOrEqual":      true,
	"toBeCloseTo":              true,
	"toMatch":                  true,
	"toContain":                true,
	"toContainEqual":           true,
	"toHaveLength":             true,
	"toHaveProperty":           true,
	"toThrow":                  true,
	"toThrowError":             true,
	"toHaveBeenCalled":         true,
	"toHaveBeenCalledTimes":    true,
	"toHaveBeenCalledWith":     true,
	"toHaveBeenLastCalledWith": true,
	"toHaveBeenNthCalledWith":  true,
	"toHaveReturned":           true,
	"toHaveReturnedTimes":      true,
	"toHaveReturnedWith":       true,
	"toBeInstanceOf":           true,
	"toMatchObject":            true,
	"toMatchSnapshot":          true,
	"toMatchInlineSnapshot":    true,
}

func (w *webWalker) matchDiscardedExpectStmt(n syntax.Node, fnName string, env webEnv) (Check, bool) {
	if !n.Valid() {
		return Check{}, false
	}
	// Bare `expect(x)` or `expect(await x)` statement without a matcher.
	if n.Kind() == syntax.Call {
		if lib, ok := matchWebExpectCall(n, env); ok {
			// Testing Library getBy*/findBy* throw on missing elements, except in
			// Playwright where getBy* only builds a lazy Locator and never throws.
			// Also stay quiet if an argument itself executes a check (.should, assert*, expect(...).m())
			// or directly calls a same-file helper function (which may contain a check of its own).
			for _, arg := range n.All(syntax.PartArguments) {
				val := argValue(arg)
				if (lib != "playwright" && argCallsThrowingQuery(val)) || argContainsWebCheck(val, env) ||
					(val.Kind() != syntax.Function && val.Kind() != syntax.Lambda && hasLocalCall(val, nil, w.fileLocalFns())) {
					return Check{}, false
				}
			}
			return newDiscardedCheck(w.tree, fnName, n.Span(), lib, w.lang,
				"expect(...) has no matcher, so its value is never checked"), true
		}
		return Check{}, false
	}
	// Uncalled matcher property statement: `expect(x).toBeTruthy;` / `expect(x).not.toBeNull;`
	// Only for Jest, Vitest, and Playwright (never Chai, which uses property assertions).
	if n.Kind() == syntax.Member {
		name := n.One(syntax.PartName)
		if !name.Valid() || !jestCallableMatchers[name.Name()] {
			return Check{}, false
		}
		cur := n.One(syntax.PartObject)
		for cur.Valid() && cur.Kind() == syntax.Member {
			mod := cur.One(syntax.PartName)
			if !mod.Valid() || (mod.Name() != "not" && mod.Name() != "resolves" && mod.Name() != "rejects") {
				return Check{}, false
			}
			cur = cur.One(syntax.PartObject)
		}
		lib, ok := matchWebExpectCall(cur, env)
		if !ok || (lib != "jest" && lib != "vitest" && lib != "playwright") {
			return Check{}, false
		}
		return newDiscardedCheck(w.tree, fnName, n.Span(), lib, w.lang,
			"expect(...)."+name.Name()+" is not called, so its value is never checked"), true
	}
	return Check{}, false
}

func matchWebExpectCall(n syntax.Node, env webEnv) (string, bool) {
	if !n.Valid() || n.Kind() != syntax.Call {
		return "", false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Name {
		return "", false
	}
	lib, ok := env.expectAliases[callee.Name()]
	return lib, ok
}

func pyDiscardedComparisonReason(n syntax.Node, env *pyEnv, lenShadowed bool) (string, bool) {
	if !n.Valid() || n.Kind() != syntax.OperatorNode {
		return "", false
	}
	hasCompare := false
	for _, op := range strings.Fields(n.Attr(syntax.AttrOps)) {
		switch op {
		case "identity", "not_identity":
			return "standalone `is`/`is not` comparison without assert discards its result", true
		case "eq", "ne", "lt", "le", "gt", "ge", "in", "not_in":
			hasCompare = true
		}
	}
	if !hasCompare {
		return "", false
	}
	for _, op := range n.All(syntax.PartOperands) {
		if op.Kind() != syntax.Call {
			continue
		}
		callee := op.One(syntax.PartCallee)
		if !callee.Valid() {
			continue
		}
		if !lenShadowed && callee.Kind() == syntax.Name && callee.Name() == "len" {
			return "standalone comparison with len(...) without assert discards its result", true
		}
		if env != nil && env.resolveRef(callee) == "pytest.approx" {
			return "standalone comparison with pytest.approx(...) without assert discards its result", true
		}
	}
	return "", false
}

func goDiscardedCheckReason(n syntax.Node, bindings map[string]goBinding) (string, string, bool) {
	if !n.Valid() || n.Kind() != syntax.Call {
		return "", "", false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() || callee.Kind() != syntax.Member {
		return "", "", false
	}
	obj := callee.One(syntax.PartObject)
	name := callee.One(syntax.PartName)
	if !obj.Valid() || obj.Kind() != syntax.Name || !name.Valid() {
		return "", "", false
	}
	b, ok := bindings[obj.Name()]
	if !ok {
		return "", "", false
	}
	args := n.All(syntax.PartArguments)
	switch b.kind {
	case goBindReflect:
		if name.Name() == "DeepEqual" && len(args) == 2 {
			return "reflect", "reflect.DeepEqual result is discarded, so its value is never checked", true
		}
	case goBindCmp:
		// Quiet if options are passed (more than 2 arguments).
		if (name.Name() == "Equal" || name.Name() == "Diff") && len(args) == 2 {
			return "cmp", "cmp." + name.Name() + " result is discarded, so its value is never checked", true
		}
	case goBindPackage, goBindObject:
		if name.Name() == "ObjectsAreEqual" || name.Name() == "ObjectsAreEqualValues" {
			return "testify/" + b.lib, name.Name() + " result is discarded, so its value is never checked", true
		}
	}
	return "", "", false
}

func rustHasCustomMatches(root syntax.Node) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found {
			return
		}
		switch n.Kind() {
		case syntax.Function:
			if n.Attr(syntax.AttrSpace) == "macro" && n.Name() == "matches" {
				found = true
				return
			}
		case syntax.Import:
			if p := n.One(syntax.PartPath); p.Valid() {
				src := n.Tree().Source(p.Span())
				if src == "matches" || strings.HasSuffix(src, "::matches") {
					found = true
					return
				}
			}
			for _, entry := range n.All(syntax.PartNames) {
				v := entry.One(syntax.PartValue)
				if !v.Valid() {
					v = entry.One(syntax.PartKey)
				}
				if v.Valid() && v.Kind() == syntax.Name && v.Name() == "matches" {
					found = true
					return
				}
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(root)
	return found
}

func rustIsMatchesMacroCall(n syntax.Node) bool {
	if !n.Valid() || n.Kind() != syntax.Call || n.Attr(syntax.AttrForm) != "macro" {
		return false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if callee.Kind() == syntax.Name {
		return callee.Name() == "matches"
	}
	if callee.Kind() == syntax.Member {
		name := callee.One(syntax.PartName)
		obj := callee.One(syntax.PartObject)
		if !name.Valid() || name.Name() != "matches" || !obj.Valid() {
			return false
		}
		prefix := strings.TrimPrefix(strings.TrimSpace(callee.Tree().Source(obj.Span())), "::")
		return prefix == "std" || prefix == "core"
	}
	return false
}

func goIsBenchmarkParam(fn syntax.Node, testingAliases map[string]bool) bool {
	for _, p := range fn.All(syntax.PartParameters) {
		if p.Kind() != syntax.Parameter {
			continue
		}
		typ := p.One(syntax.PartType)
		if !typ.Valid() {
			continue
		}
		src := strings.TrimPrefix(strings.TrimSpace(fn.Tree().Source(typ.Span())), "*")
		pkg, typeName, ok := strings.Cut(src, ".")
		if ok && testingAliases[pkg] && typeName == "B" {
			return true
		}
	}
	return false
}

var testingLibraryThrowingQueries = map[string]bool{
	"getByRole": true, "getByLabelText": true, "getByPlaceholderText": true, "getByText": true,
	"getByDisplayValue": true, "getByAltText": true, "getByTitle": true, "getByTestId": true,
	"getAllByRole": true, "getAllByLabelText": true, "getAllByPlaceholderText": true, "getAllByText": true,
	"getAllByDisplayValue": true, "getAllByAltText": true, "getAllByTitle": true, "getAllByTestId": true,
	"findByRole": true, "findByLabelText": true, "findByPlaceholderText": true, "findByText": true,
	"findByDisplayValue": true, "findByAltText": true, "findByTitle": true, "findByTestId": true,
	"findAllByRole": true, "findAllByLabelText": true, "findAllByPlaceholderText": true, "findAllByText": true,
	"findAllByDisplayValue": true, "findAllByAltText": true, "findAllByTitle": true, "findAllByTestId": true,
}

func argContainsWebCheck(n syntax.Node, env webEnv) bool {
	if !n.Valid() || n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
		return false
	}
	if n.Kind() == syntax.Call && webCallIsCheckChain(n, env) {
		return true
	}
	for _, ch := range n.Children() {
		if argContainsWebCheck(ch, env) {
			return true
		}
	}
	return false
}

func argCallsThrowingQuery(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	// Calls inside a function/lambda argument do not run unless a matcher invokes them.
	if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
		return false
	}
	if n.Kind() == syntax.Call {
		if callee := n.One(syntax.PartCallee); callee.Valid() {
			name := callee.Name()
			if callee.Kind() == syntax.Member {
				if nm := callee.One(syntax.PartName); nm.Valid() {
					name = nm.Name()
				}
			}
			if testingLibraryThrowingQueries[name] {
				return true
			}
		}
	}
	for _, ch := range n.Children() {
		if argCallsThrowingQuery(ch) {
			return true
		}
	}
	return false
}

func goFnCallsRecover(fn syntax.Node) bool {
	found := false
	var visit func(syntax.Node)
	visit = func(n syntax.Node) {
		if !n.Valid() || found {
			return
		}
		if n != fn && n.Kind() == syntax.Function {
			return
		}
		if n.Kind() == syntax.Call {
			if c := n.One(syntax.PartCallee); c.Valid() && c.Kind() == syntax.Name && c.Name() == "recover" {
				found = true
				return
			}
		}
		for _, ch := range n.Children() {
			visit(ch)
		}
	}
	visit(fn)
	return found
}

func isInsideExpectArg(fn syntax.Node, env webEnv) bool {
	arg := fn.Parent()
	if !arg.Valid() || arg.Kind() != syntax.Argument {
		return false
	}
	call := arg.Parent()
	if !call.Valid() || call.Kind() != syntax.Call {
		return false
	}
	_, ok := matchWebExpectCall(call, env)
	return ok
}
