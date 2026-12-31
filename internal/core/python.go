package core

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extractPythonChecks walks one parsed Python tree and returns all recognized checks
// with their T405 and T409 facts. Loss suppression is applied uniformly in scan.go.
func extractPythonChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	env := collectPyEnv(root)
	var out []Check
	tracker := newHandlerTracker()
	w := &pyWalker{
		tree:        tree,
		tracker:     tracker,
		sameFileFns: collectSameFileFnNames(root),
		out:         &out,
	}
	w.walkNode(root, "", "", env, testScope{})
	out = append(out, tracker.evaluate(tree)...)
	return out
}

type pyWalker struct {
	tree        *syntax.Tree
	tracker     *handlerTracker
	sameFileFns map[string]bool
	out         *[]Check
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
func (w *pyWalker) walkNode(n syntax.Node, fnName, classLib string, env *pyEnv, tc testScope) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Class:
		lib := ""
		if clsName := n.Name(); clsName != "" {
			lib = env.testCaseClasses[clsName]
		}
		for _, m := range n.All(syntax.PartMembers) {
			w.walkNode(m, "", lib, env, testScope{inSuppressed: tc.inSuppressed})
		}
		return
	case syntax.Function:
		name := n.Name()
		isTestFn := strings.HasPrefix(name, "test")
		sub := tc
		if isTestFn && !w.pySkipsErrorHandler(n, env) {
			sub = testScope{testID: w.tracker.newTestID(), testRoot: n, inTest: true}
		} else if tc.testID != 0 {
			sub.inNested = true
		}
		sub.inTest = isTestFn
		sub.inSuppressed = false
		fnEnv := env
		if fnName != "" {
			fnEnv = fnEnv.setNames(pyBoundNames(n), pyBinding{})
		}
		body := n.One(syntax.PartBody)
		if body.Valid() {
			fnEnv = pyUnbindLocalNames(fnEnv, body)
		}
		for _, p := range n.All(syntax.PartParameters) {
			if p.Kind() == syntax.Parameter {
				fnEnv = fnEnv.setNames(pyBoundNames(p), pyUnknownBinding)
			}
		}
		if body.Valid() {
			w.walkNode(body, name, classLib, fnEnv, sub)
		}
		return
	case syntax.Block:
		blk := tc
		blkEnv := env
		for _, ch := range n.All(syntax.PartItems) {
			if ch.Kind() != syntax.Binding && blk.inTest && !blk.inSuppressed {
				if reason, ok := pyDiscardedComparisonReason(ch, blkEnv, !blkEnv.hasBuiltinLen()); ok {
					*w.out = append(*w.out, newDiscardedCheck(w.tree, fnName, ch.Span(), "python", "py", reason))
					continue
				}
			}
			w.walkNode(ch, fnName, classLib, blkEnv, blk)
			if next := pyFlowStmt(blkEnv, ch); next != nil {
				blkEnv = next
			} else {
				blkEnv = blkEnv.empty()
			}
		}
		return
	case syntax.Branch:
		if n.One(syntax.PartSubject).Valid() {
			w.walkNode(n.One(syntax.PartSubject), fnName, classLib, env, tc)
			for _, arm := range n.All(syntax.PartArms) {
				armEnv := env
				for _, pat := range arm.All(syntax.PartPatterns) {
					armEnv = armEnv.setNames(pyBoundNames(pat), pyUnknownBinding)
				}
				w.walkNode(arm.One(syntax.PartTest), fnName, classLib, armEnv, tc)
				w.walkNode(arm.One(syntax.PartBody), fnName, classLib, armEnv, tc)
			}
			return
		}
	case syntax.Loop:
		body := n.One(syntax.PartBody)
		bodyEnv := env.setNames(pyBoundNames(n), pyUnknownBinding)
		elseEnv := pyJoinNestedBindings(bodyEnv, body)
		w.walkNode(n.One(syntax.PartTest), fnName, classLib, env, tc)
		w.walkNode(n.One(syntax.PartOver), fnName, classLib, env, tc)
		w.walkNode(body, fnName, classLib, bodyEnv, tc)
		w.walkNode(n.One(syntax.PartOtherwise), fnName, classLib, elseEnv, tc)
		return
	case syntax.Try:
		sup := tc
		sup.inSuppressed = true
		tryBody := n.One(syntax.PartBody)
		hasElse := n.One(syntax.PartOtherwise).Valid()
		w.walkNode(tryBody, fnName, classLib, env, sup)
		tryOut := pyFlowStmt(env, tryBody)
		handlerBase := pyJoinNestedBindings(env, tryBody)
		for _, h := range n.All(syntax.PartHandlers) {
			hEnv := handlerBase.setNames(pyBoundNames(h), pyUnknownBinding)
			if h.Kind() == syntax.Handler && tc.testID != 0 {
				if errName := extractHandlerErrName(h); errName != "" {
					if body := h.One(syntax.PartBody); body.Valid() {
						hi := w.tracker.addHandler(&errorHandler{
							testID:      tc.testID,
							testRoot:    tc.testRoot,
							stmt:        n,
							handler:     h,
							body:        body,
							tryBody:     tryBody,
							errName:     errName,
							lang:        "py",
							fnName:      fnName,
							hasElse:     hasElse,
							inNestedFn:  tc.inNested || tc.active != nil,
							sameFileFns: w.sameFileFns,
						})
						sub := sup
						sub.active = hi
						w.walkNode(body, fnName, classLib, hEnv, sub)
						continue
					}
				}
			}
			w.walkNode(h, fnName, classLib, hEnv, sup)
		}
		if tryOut != nil {
			w.walkNode(n.One(syntax.PartOtherwise), fnName, classLib, tryOut, sup)
		}
		finallyEnv := handlerBase
		for _, h := range n.All(syntax.PartHandlers) {
			finallyEnv = pyJoinNestedBindings(finallyEnv, h)
		}
		w.walkNode(n.One(syntax.PartFinally), fnName, classLib, finallyEnv, sup)
		return
	case syntax.Resource:
		// Check if this is a recognized expected-error `with` / `async with` block.
		if lib := w.expectedErrorLib(n, classLib, env, false); lib != "" {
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
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
			if caughtName, _ := w.expectedErrorBinding(n, classLib, env); caughtName != "" {
				if body := n.One(syntax.PartBody); body.Valid() {
					w.walkExpectedErrorBody(body.All(syntax.PartItems), fnName, classLib, caughtName, env)
					return
				}
			}
		} else if tc.testID != 0 && w.expectedErrorLib(n, classLib, env, true) != "" {
			// A shadowed expected-error call dropped out of env; keep T410 quiet.
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
		}
		sup := tc
		sup.inSuppressed = true
		resEnv := env.setNames(pyBoundNames(n), pyUnknownBinding)
		for _, item := range n.All(syntax.PartItems) {
			w.walkNode(item, fnName, classLib, env, sup)
		}
		w.walkNode(n.One(syntax.PartBody), fnName, classLib, resEnv, sup)
		return
	case syntax.Call:
		if c, ok := w.asCheck(n, fnName, classLib, env); ok {
			*w.out = append(*w.out, c)
			posErr := false
			if tc.active != nil {
				callee := n.One(syntax.PartCallee)
				assertName := callee.Name()
				if callee.Kind() == syntax.Member {
					if nm := callee.One(syntax.PartName); nm.Valid() {
						assertName = nm.Name()
					}
				}
				posErr = pyCheckReadsErrInCondition(n, assertName, tc.active.errName)
			}
			w.tracker.recordCheck(tc.testID, n.Span(), tc.active, posErr)
			if pyCallFailsTest(n, classLib, env, false) || pyCheckAlwaysFailsInHandler(n, tc.active) {
				w.tracker.recordFailCall(tc.active, n.Span())
			}
			return
		}
		if tc.testID != 0 {
			if pyCallFailsTest(n, classLib, env, true) {
				w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
				w.tracker.recordFailCall(tc.active, n.Span())
			} else if env.expectedErrorCallLib(n, classLib, true, true) != "" ||
				(tc.active == nil && pyHasAssertPrefix(n.One(syntax.PartCallee))) {
				w.tracker.recordCheck(tc.testID, n.Span(), tc.active, false)
			}
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, classLib, env, tc)
	}
}

func pyHasAssertPrefix(callee syntax.Node) bool {
	for callee.Valid() {
		switch callee.Kind() {
		case syntax.Name:
			return strings.HasPrefix(callee.Name(), "assert")
		case syntax.Member:
			if m := callee.One(syntax.PartName); m.Valid() && strings.HasPrefix(m.Name(), "assert") {
				return true
			}
			callee = callee.One(syntax.PartObject)
		default:
			return false
		}
	}
	return false
}

func (w *pyWalker) pySkipsErrorHandler(fn syntax.Node, env *pyEnv) bool {
	for _, ann := range fn.All(syntax.PartAnnotations) {
		val := ann.One(syntax.PartValue)
		if !val.Valid() {
			continue
		}
		target := val
		if val.Kind() == syntax.Call {
			target = val.One(syntax.PartCallee)
		}
		if env.matchesRef(target, true, func(q string) bool {
			return q == "hypothesis.given" || q == "pytest.mark.xfail" || q == "unittest.expectedFailure"
		}) {
			return true
		}
	}
	return false
}

func (w *pyWalker) expectedErrorLib(res syntax.Node, classLib string, env *pyEnv, allowMayBe bool) string {
	for _, item := range res.All(syntax.PartItems) {
		val := item
		if item.Kind() == syntax.Binding {
			val = item.One(syntax.PartValues)
		}
		if val.Valid() {
			if lib := env.expectedErrorCallLib(val, classLib, false, allowMayBe); lib != "" {
				return lib
			}
		}
	}
	return ""
}

// expectedErrorBinding inspects the `with` / `async with` items of a Resource node.
// Returns (caughtName, library) only if this exact block has a recognized expected-error
// call with an `as <name>` binding.
func (w *pyWalker) expectedErrorBinding(res syntax.Node, classLib string, env *pyEnv) (string, string) {
	for _, item := range res.All(syntax.PartItems) {
		if item.Kind() != syntax.Binding {
			continue
		}
		target := item.One(syntax.PartTargets)
		value := item.One(syntax.PartValues)
		if !target.Valid() || target.Kind() != syntax.Name || !value.Valid() {
			continue
		}
		if lib := env.expectedErrorBlockLib(value, classLib); lib != "" {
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
//   - Reassigning `caughtName` or having an Opaque/Loss node anywhere in the
//     block keeps T409 quiet (other rules in the block are unaffected).
func (w *pyWalker) walkExpectedErrorBody(stmts []syntax.Node, fnName, classLib, caughtName string, env *pyEnv) {
	reassignedOrUnread := pyNameAssignedInBlock(stmts, caughtName) || slices.ContainsFunc(stmts, nodeHasOpaqueOrLoss)

	// Mark which direct statements are recognized checks (for trailing window).
	// `pytest.fail` / `self.fail` / `pytest.raises` count as checks and as prior
	// statements for T409.
	isAssertCheck := make([]bool, len(stmts))
	for i, s := range stmts {
		_, ok := w.asAssertionCheck(s, fnName, classLib, env)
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

	curEnv := env
	for i, s := range stmts {
		if isAssertCheck[i] {
			c, _ := w.asAssertionCheck(s, fnName, classLib, curEnv)
			c.InExpectedErrorBlock = true
			c.TrailingCheck = i >= trailingStart
			c.HasPriorStmtInBlock = i > 0 && trailingStart > 0
			c.ReadsCaughtError = pyReadsName(s, caughtName)
			c.CaughtErrorReassignedOrUnread = reassignedOrUnread
			*w.out = append(*w.out, c)
		} else {
			// Recurse into nested statements only for T405 (and other nested with blocks),
			// never granting them T409 facts from this outer block.
			w.walkNode(s, fnName, classLib, curEnv, testScope{inSuppressed: true})
		}
		if next := pyFlowStmt(curEnv, s); next != nil {
			curEnv = next
		} else {
			curEnv = curEnv.empty()
		}
	}
}

func pyCheckAlwaysFailsInHandler(n syntax.Node, active *errorHandler) bool {
	if active == nil || !n.Valid() || n.Kind() != syntax.Call {
		return false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	args := n.All(syntax.PartArguments)
	if len(args) == 0 {
		return false
	}
	expr := argValue(args[0])
	name := callee.Name()
	if callee.Kind() == syntax.Member {
		if nm := callee.One(syntax.PartName); nm.Valid() {
			name = nm.Name()
		}
	}
	switch name {
	case "assert":
		if isLitFalse("py", expr) || isNullIdentityCheck(expr, active.errName) {
			return true
		}
	case "assertTrue":
		if isLitBool("py", expr, false) {
			return true
		}
	}
	return false
}

func pyCallFailsTest(n syntax.Node, classLib string, env *pyEnv, allowMayBe bool) bool {
	if !n.Valid() || n.Kind() != syntax.Call {
		return false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return false
	}
	if env.matchesRef(callee, allowMayBe, func(q string) bool { return q == "pytest.fail" }) {
		return true
	}
	if classLib != "" && callee.Kind() == syntax.Member {
		obj := callee.One(syntax.PartObject)
		name := callee.One(syntax.PartName)
		if obj.Valid() && obj.Kind() == syntax.Name && obj.Name() == "self" && name.Valid() && name.Name() == "fail" {
			return true
		}
	}
	return false
}

func (w *pyWalker) asCheck(n syntax.Node, fnName, classLib string, env *pyEnv) (Check, bool) {
	if c, ok := w.asAssertionCheck(n, fnName, classLib, env); ok {
		return c, true
	}
	if !pyCallFailsTest(n, classLib, env, false) {
		return Check{}, false
	}
	lib := classLib
	if env.resolveRef(n.One(syntax.PartCallee)) == "pytest.fail" {
		lib = "pytest"
	}
	return Check{
		Path:     w.tree.Path(),
		Function: fnName,
		Span:     n.Span(),
		Text:     w.tree.Source(n.Span()),
		Library:  lib,
		Language: "py",
	}, true
}

func (w *pyWalker) asAssertionCheck(n syntax.Node, fnName, classLib string, env *pyEnv) (Check, bool) {
	if !n.Valid() || n.Kind() != syntax.Call {
		return Check{}, false
	}
	callee := n.One(syntax.PartCallee)
	if !callee.Valid() {
		return Check{}, false
	}
	hasLen := env.hasBuiltinLen()
	// Built-in `assert <expr> [, <msg>]`.
	if callee.Kind() == syntax.Name && callee.Name() == "assert" && callee.Attr(syntax.AttrSpace) == "keyword" {
		args := n.All(syntax.PartArguments)
		constTrue := false
		constReason := ""
		if len(args) >= 1 {
			expr := argValue(args[0])
			constTrue, constReason = constantTrueForm("py", expr, hasNonLiteralArg(args[1:]))
			if !constTrue && hasLen {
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
			if !constTrue && hasLen {
				constTrue, constReason = isNonNegativeLenComparison("py", cond)
			}
		} else if hasLen && len(args) >= 2 {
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
	if pyNodeBindsName(n, targetName) {
		return true
	}
	switch n.Kind() {
	case syntax.Function, syntax.Class, syntax.Lambda, syntax.Comprehension:
		return false
	}
	for _, ch := range n.Children() {
		if pyNodeAssignsName(ch, targetName) {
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
