package core

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extractPythonChecks walks one parsed Python tree and returns all recognized checks
// with their T405 and T409 facts. Loss suppression is applied uniformly in scan.go.
func extractPythonChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	env := collectPyEnv(root)
	var out []Check
	w := &pyWalker{
		tree: tree,
		env:  env,
		out:  &out,
	}
	w.walkNode(root, "", "", false, false, pyRootShadowsName(root, "len"))
	return out
}

type pyWalker struct {
	tree *syntax.Tree
	env  *pyEnv
	out  *[]Check
}

// nodeHasLoss reports whether n or any descendant contains a syntax.Loss node.
func nodeHasLoss(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Loss {
		return true
	}
	for _, ch := range n.Children() {
		if nodeHasLoss(ch) {
			return true
		}
	}
	return false
}

// walkNode visits all children of every statement/expression kind so nothing
// (such as `match` statements) is silently skipped. Only T409 inspects
// the direct statements of a recognized expected-error `with` / `async with` block.
func (w *pyWalker) walkNode(n syntax.Node, fnName, classLib string, inTest, inSuppressed, lenShadowed bool) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Class:
		lib := ""
		if clsName := n.Name(); clsName != "" {
			lib = w.env.testCaseClasses[clsName]
		}
		for _, m := range n.All(syntax.PartMembers) {
			w.walkNode(m, "", lib, false, inSuppressed, lenShadowed)
		}
		return
	case syntax.Function:
		name := n.Name()
		fnLenShadow := lenShadowed || pyParamsContainName(n, "len")
		if body := n.One(syntax.PartBody); body.Valid() {
			w.walkNode(body, name, classLib, strings.HasPrefix(name, "test"), false, fnLenShadow)
		}
		return
	case syntax.Block:
		blkLenShadow := lenShadowed
		for _, ch := range n.All(syntax.PartItems) {
			if ch.Kind() == syntax.Binding {
				for _, t := range ch.All(syntax.PartTargets) {
					if pyTargetMentionsName(t, "len") {
						blkLenShadow = true
					}
				}
			} else if inTest && !inSuppressed {
				if reason, ok := pyDiscardedComparisonReason(ch, w.env, blkLenShadow); ok {
					*w.out = append(*w.out, newDiscardedCheck(w.tree, fnName, ch.Span(), "python", "py", reason))
					continue
				}
			}
			w.walkNode(ch, fnName, classLib, inTest, inSuppressed, blkLenShadow)
		}
		return
	case syntax.Try:
		for _, ch := range n.Children() {
			w.walkNode(ch, fnName, classLib, inTest, true, lenShadowed)
		}
		return
	case syntax.Resource:
		// Check if this is a recognized expected-error `with` / `async with` block.
		if lib := w.expectedErrorLib(n, classLib); lib != "" {
			// pytest.raises / assertRaises itself counts as a recognized check
			// (so a file whose only check is `with pytest.raises(...)` is not unread).
			*w.out = append(*w.out, Check{
				Path:     w.tree.Path(),
				Function: fnName,
				Span:     n.Span(),
				Text:     w.tree.Source(n.Span()),
				Library:  lib,
				Language: "py",
			})
			if caughtName, _ := w.expectedErrorBinding(n, classLib); caughtName != "" {
				if body := n.One(syntax.PartBody); body.Valid() {
					w.walkExpectedErrorBody(body.All(syntax.PartItems), fnName, classLib, caughtName, lenShadowed)
					return
				}
			}
		}
		for _, ch := range n.Children() {
			w.walkNode(ch, fnName, classLib, inTest, true, lenShadowed)
		}
		return
	case syntax.Call:
		if c, ok := w.asCheck(n, fnName, classLib, lenShadowed); ok {
			*w.out = append(*w.out, c)
			return
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, classLib, inTest, inSuppressed, lenShadowed)
	}
}

func (w *pyWalker) expectedErrorLib(res syntax.Node, classLib string) string {
	for _, item := range res.All(syntax.PartItems) {
		val := item
		if item.Kind() == syntax.Binding {
			val = item.One(syntax.PartValues)
		}
		if val.Valid() {
			if lib := w.env.expectedErrorBlockLib(val, classLib); lib != "" {
				return lib
			}
		}
	}
	return ""
}

// expectedErrorBinding inspects the `with` / `async with` items of a Resource node.
// Returns (caughtName, library) only if this exact block has a recognized expected-error
// call with an `as <name>` binding.
func (w *pyWalker) expectedErrorBinding(res syntax.Node, classLib string) (string, string) {
	for _, item := range res.All(syntax.PartItems) {
		if item.Kind() != syntax.Binding {
			continue
		}
		target := item.One(syntax.PartTargets)
		value := item.One(syntax.PartValues)
		if !target.Valid() || target.Kind() != syntax.Name || !value.Valid() {
			continue
		}
		if lib := w.env.expectedErrorBlockLib(value, classLib); lib != "" {
			return target.Name(), lib
		}
	}
	return "", ""
}

// walkExpectedErrorBody evaluates direct statements of a recognized expected-error
// block for T409:
//   - Only direct statements of this block (NOT inside try/except/finally/if/nested fn).
//   - Must be trailing checks with >= 1 non-check statement before them.
//   - Must read `caughtName`.
//   - Reassigning `caughtName` anywhere in the block keeps T409 quiet.
func (w *pyWalker) walkExpectedErrorBody(stmts []syntax.Node, fnName, classLib, caughtName string, lenShadowed bool) {
	reassigned := pyNameAssignedInBlock(stmts, caughtName)

	// Mark which direct statements are recognized checks (for trailing window).
	// `pytest.fail` / `self.fail` / `pytest.raises` count as checks and as prior
	// statements for T409.
	isAssertCheck := make([]bool, len(stmts))
	for i, s := range stmts {
		_, ok := w.asAssertionCheck(s, fnName, classLib, lenShadowed)
		isAssertCheck[i] = ok
	}

	// Trailing check window starts at the earliest index such that every stmt >= start is an assertion check.
	trailingStart := len(stmts)
	for i := len(stmts) - 1; i >= 0; i-- {
		if isAssertCheck[i] {
			trailingStart = i
		} else {
			break
		}
	}

	for i, s := range stmts {
		if isAssertCheck[i] {
			c, _ := w.asAssertionCheck(s, fnName, classLib, lenShadowed)
			c.InExpectedErrorBlock = true
			c.TrailingCheck = i >= trailingStart
			c.HasPriorStmtInBlock = i > 0 && trailingStart > 0
			c.ReadsCaughtError = pyReadsName(s, caughtName)
			c.CaughtErrorReassigned = reassigned
			*w.out = append(*w.out, c)
			continue
		}
		// Recurse into nested statements only for T405 (and other nested with blocks),
		// never granting them T409 facts from this outer block.
		w.walkNode(s, fnName, classLib, false, true, lenShadowed)
	}
}

func (w *pyWalker) asCheck(n syntax.Node, fnName, classLib string, lenShadowed bool) (Check, bool) {
	if c, ok := w.asAssertionCheck(n, fnName, classLib, lenShadowed); ok {
		return c, true
	}
	if !n.Valid() || n.Kind() != syntax.Call {
		return Check{}, false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return Check{}, false
	}
	// pytest.fail(...) and self.fail(...) count as recognized checks.
	if w.env.resolveRef(callee) == "pytest.fail" {
		return Check{
			Path:     w.tree.Path(),
			Function: fnName,
			Span:     n.Span(),
			Text:     w.tree.Source(n.Span()),
			Library:  "pytest",
			Language: "py",
		}, true
	}
	if classLib != "" && callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == "self" && name.Valid() && name.Name() == "fail" {
			return Check{
				Path:     w.tree.Path(),
				Function: fnName,
				Span:     n.Span(),
				Text:     w.tree.Source(n.Span()),
				Library:  classLib,
				Language: "py",
			}, true
		}
	}
	return Check{}, false
}

func (w *pyWalker) asAssertionCheck(n syntax.Node, fnName, classLib string, lenShadowed bool) (Check, bool) {
	if !n.Valid() || n.Kind() != syntax.Call {
		return Check{}, false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return Check{}, false
	}
	// Built-in `assert <expr> [, <msg>]`.
	if callee.Kind() == syntax.Name && callee.Name() == "assert" && callee.Attr(syntax.AttrSpace) == "keyword" {
		args := n.All(syntax.PartArguments)
		constTrue := false
		constReason := ""
		if len(args) >= 1 {
			expr := argValue(args[0])
			constTrue, constReason = constantTrueForm("py", expr, hasNonLiteralArg(args[1:]))
			if !constTrue && !lenShadowed {
				constTrue, constReason = isNonNegativeLenComparison("py", expr)
			}
		}
		return Check{
			Path:           w.tree.Path(),
			Function:       fnName,
			Span:           n.Span(),
			Text:           w.tree.Source(n.Span()),
			Library:        "assert",
			Language:       "py",
			ConstantTrue:   constTrue,
			ConstantReason: constReason,
		}, true
	}
	// `self.assert*` inside a recognized TestCase subclass.
	if isUnittestAssertCall(n, classLib) {
		name := callee.One(syntax.PartName).Name()
		args := n.All(syntax.PartArguments)
		constTrue := false
		constReason := ""
		if name == "assertTrue" && len(args) >= 1 {
			cond, rest := pyUnittestAssertTrueArgs(args)
			constTrue, constReason = constantTrueForm("py", cond, hasNonLiteralArg(rest))
			if !constTrue && !lenShadowed {
				constTrue, constReason = isNonNegativeLenComparison("py", cond)
			}
		} else if !lenShadowed && len(args) >= 2 {
			if name == "assertGreaterEqual" && isBuiltinLenCall(argValue(args[0])) && isZeroLiteral(argValue(args[1])) {
				constTrue, constReason = true, "len(...) is never negative, so assertGreaterEqual(len(...), 0) always passes"
			} else if name == "assertLessEqual" && isZeroLiteral(argValue(args[0])) && isBuiltinLenCall(argValue(args[1])) {
				constTrue, constReason = true, "len(...) is never negative, so assertLessEqual(0, len(...)) always passes"
			}
		}
		return Check{
			Path:           w.tree.Path(),
			Function:       fnName,
			Span:           n.Span(),
			Text:           w.tree.Source(n.Span()),
			Library:        classLib,
			Language:       "py",
			ConstantTrue:   constTrue,
			ConstantReason: constReason,
		}, true
	}
	return Check{}, false
}

// pyUnittestAssertTrueArgs extracts the condition and remaining arguments of
// self.assertTrue(...), honoring keyword `expr=` when present.
func pyUnittestAssertTrueArgs(args []syntax.Node) (syntax.Node, []syntax.Node) {
	for i, a := range args {
		if a.Valid() && a.Kind() == syntax.Argument && a.Attr(syntax.AttrSpread) == "" && a.Attr(syntax.AttrLabel) == "expr" {
			rest := make([]syntax.Node, 0, len(args)-1)
			rest = append(rest, args[:i]...)
			rest = append(rest, args[i+1:]...)
			return a.One(syntax.PartValue), rest
		}
	}
	return argValue(args[0]), args[1:]
}

// pyNameAssignedInBlock reports whether targetName is assigned anywhere inside stmts
// (including nested compound statements inside the block, excluding nested defs/classes).
func pyNameAssignedInBlock(stmts []syntax.Node, targetName string) bool {
	for _, s := range stmts {
		if pyNodeAssignsName(s, targetName) {
			return true
		}
	}
	return false
}

func pyNodeAssignsName(n syntax.Node, targetName string) bool {
	if !n.Valid() {
		return false
	}
	switch n.Kind() {
	case syntax.Function, syntax.Class, syntax.Lambda:
		return false
	case syntax.Binding:
		for _, t := range n.All(syntax.PartTargets) {
			if pyTargetMentionsName(t, targetName) {
				return true
			}
		}
	}
	for _, ch := range n.Children() {
		if pyNodeAssignsName(ch, targetName) {
			return true
		}
	}
	return false
}

func pyTargetMentionsName(n syntax.Node, targetName string) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Name {
		return n.Name() == targetName
	}
	for _, ch := range n.Children() {
		if pyTargetMentionsName(ch, targetName) {
			return true
		}
	}
	return false
}

// pyReadsName reports whether n reads identifier targetName anywhere inside it.
func pyReadsName(n syntax.Node, targetName string) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() == syntax.Name && n.Attr(syntax.AttrSpace) != "keyword" && n.Name() == targetName {
		// Do not count the attribute name in `obj.targetName`.
		p := n.Parent()
		if p.Valid() && p.Kind() == syntax.Member && p.One(syntax.PartName) == n {
			return false
		}
		return true
	}
	for _, ch := range n.Children() {
		if pyReadsName(ch, targetName) {
			return true
		}
	}
	return false
}
