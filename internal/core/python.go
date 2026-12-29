package core

import (
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extractPythonChecks walks one parsed Python tree and returns all recognized checks
// with their T405 and T409 facts.
func extractPythonChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	env := collectPyEnv(root)
	var out []Check
	w := &pyWalker{
		tree: tree,
		env:  env,
		out:  &out,
	}
	w.walkBlock(root.All(syntax.PartItems), "", "")
	return out
}

type pyWalker struct {
	tree *syntax.Tree
	env  *pyEnv
	out  *[]Check
}

func (w *pyWalker) walkBlock(stmts []syntax.Node, fnName, classLib string) {
	for _, stmt := range stmts {
		w.walkStmt(stmt, fnName, classLib)
	}
}

func (w *pyWalker) walkStmt(stmt syntax.Node, fnName, classLib string) {
	if !stmt.Valid() {
		return
	}
	switch stmt.Kind() {
	case syntax.Class:
		lib := ""
		if clsName := stmt.Name(); clsName != "" {
			lib = w.env.testCaseClasses[clsName]
		}
		for _, m := range stmt.All(syntax.PartMembers) {
			w.walkStmt(m, "", lib)
		}
	case syntax.Function:
		name := stmt.Name()
		if body := stmt.One(syntax.PartBody); body.Valid() {
			w.walkBlock(body.All(syntax.PartItems), name, classLib)
		}
	case syntax.Resource:
		// Check if this is a recognized expected-error `with` / `async with` block.
		if caughtName, lib := w.expectedErrorBinding(stmt, classLib); caughtName != "" && lib != "" {
			if body := stmt.One(syntax.PartBody); body.Valid() {
				w.walkExpectedErrorBody(body.All(syntax.PartItems), fnName, classLib, caughtName)
				return
			}
		}
		if body := stmt.One(syntax.PartBody); body.Valid() {
			w.walkBlock(body.All(syntax.PartItems), fnName, classLib)
		}
	case syntax.Branch:
		for _, arm := range stmt.All(syntax.PartArms) {
			if body := arm.One(syntax.PartBody); body.Valid() {
				w.walkBlock(body.All(syntax.PartItems), fnName, classLib)
			}
		}
	case syntax.Loop:
		if body := stmt.One(syntax.PartBody); body.Valid() {
			w.walkBlock(body.All(syntax.PartItems), fnName, classLib)
		}
		if otherwise := stmt.One(syntax.PartOtherwise); otherwise.Valid() {
			w.walkBlock(otherwise.All(syntax.PartItems), fnName, classLib)
		}
	case syntax.Try:
		if body := stmt.One(syntax.PartBody); body.Valid() {
			w.walkBlock(body.All(syntax.PartItems), fnName, classLib)
		}
		for _, h := range stmt.All(syntax.PartHandlers) {
			if body := h.One(syntax.PartBody); body.Valid() {
				w.walkBlock(body.All(syntax.PartItems), fnName, classLib)
			}
		}
		if otherwise := stmt.One(syntax.PartOtherwise); otherwise.Valid() {
			w.walkBlock(otherwise.All(syntax.PartItems), fnName, classLib)
		}
		if fin := stmt.One(syntax.PartFinally); fin.Valid() {
			w.walkBlock(fin.All(syntax.PartItems), fnName, classLib)
		}
	case syntax.Call:
		if c, ok := w.asCheck(stmt, fnName, classLib); ok {
			*w.out = append(*w.out, c)
		}
	}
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
// block for T409 (579, 581):
//   - Only direct statements of this block (NOT inside try/except/finally/if/nested fn).
//   - Must be trailing checks with >= 1 non-check statement before them.
//   - Must read `caughtName`.
//   - Reassigning `caughtName` anywhere in the block keeps T409 quiet.
func (w *pyWalker) walkExpectedErrorBody(stmts []syntax.Node, fnName, classLib, caughtName string) {
	reassigned := pyNameAssignedInBlock(stmts, caughtName)

	// Mark which direct statements are recognized checks.
	isCheck := make([]bool, len(stmts))
	for i, s := range stmts {
		_, ok := w.asCheck(s, fnName, classLib)
		isCheck[i] = ok
	}

	// Trailing check window starts at the earliest index such that every stmt >= start is a check.
	trailingStart := len(stmts)
	for i := len(stmts) - 1; i >= 0; i-- {
		if isCheck[i] {
			trailingStart = i
		} else {
			break
		}
	}

	for i, s := range stmts {
		if isCheck[i] {
			c, _ := w.asCheck(s, fnName, classLib)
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
		w.walkStmt(s, fnName, classLib)
	}
}

func (w *pyWalker) asCheck(n syntax.Node, fnName, classLib string) (Check, bool) {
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
		if len(args) >= 1 {
			expr := args[0].One(syntax.PartValue)
			if !expr.Valid() {
				expr = firstChild(args[0])
			}
			hasNonLitFurther := false
			for _, extra := range args[1:] {
				ev := extra.One(syntax.PartValue)
				if !ev.Valid() {
					ev = firstChild(extra)
				}
				if ev.Valid() && ev.Kind() != syntax.Literal {
					hasNonLitFurther = true
					break
				}
			}
			constTrue = pyIsConstantTrue(expr, hasNonLitFurther)
		}
		return Check{
			Path:         w.tree.Path(),
			Function:     fnName,
			Span:         n.Span(),
			Text:         w.tree.Source(n.Span()),
			Library:      "assert",
			Language:     "py",
			ConstantTrue: constTrue,
		}, true
	}
	// `self.assert*` inside a recognized TestCase subclass.
	if isUnittestAssertCall(n, classLib) {
		name := callee.One(syntax.PartName).Name()
		args := n.All(syntax.PartArguments)
		constTrue := false
		if name == "assertTrue" && len(args) >= 1 {
			expr := args[0].One(syntax.PartValue)
			if !expr.Valid() {
				expr = firstChild(args[0])
			}
			hasNonLitFurther := false
			for _, extra := range args[1:] {
				ev := extra.One(syntax.PartValue)
				if !ev.Valid() {
					ev = firstChild(extra)
				}
				if ev.Valid() && ev.Kind() != syntax.Literal {
					hasNonLitFurther = true
					break
				}
			}
			constTrue = pyIsConstantTrue(expr, hasNonLitFurther)
		}
		return Check{
			Path:         w.tree.Path(),
			Function:     fnName,
			Span:         n.Span(),
			Text:         w.tree.Source(n.Span()),
			Library:      classLib,
			Language:     "py",
			ConstantTrue: constTrue,
		}, true
	}
	return Check{}, false
}

func firstChild(n syntax.Node) syntax.Node {
	ch := n.Children()
	if len(ch) > 0 {
		return ch[0]
	}
	return syntax.Node{}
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
