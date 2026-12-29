package core

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extractRustChecks walks one Rust file and recognizes built-in assert macros
// (`assert!`, `assert_eq!`, `assert_ne!`, and `debug_assert*` variants).
// Per 588.1: only checks inside a test function (`#[test]`, `#[tokio::test]`, etc.)
// or inside a `#[cfg(test)]` module (or under `tests/`) are judged. Assertions in
// production code are never judged.
func extractRustChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	inTestsDir := strings.HasPrefix(tree.Path(), "tests/") || strings.Contains(tree.Path(), "/tests/")
	var out []Check
	w := &rustWalker{
		tree: tree,
		out:  &out,
	}
	w.walkNode(root, "", inTestsDir)
	return out
}

type rustWalker struct {
	tree *syntax.Tree
	out  *[]Check
}

func (w *rustWalker) walkNode(n syntax.Node, fnName string, inTestScope bool) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Branch:
		// `#[cfg(test)] mod tests { ... }` is lowered by rs.yaml as a Branch with
		// AttrDecided=="build" and an arm whose test mentions `test`.
		if n.Attr(syntax.AttrDecided) == "build" && rustCfgIncludesTest(n) {
			for _, arm := range n.All(syntax.PartArms) {
				if body := arm.One(syntax.PartBody); body.Valid() {
					w.walkNode(body, fnName, true)
				}
			}
			return
		}
	case syntax.Function:
		name := n.Name()
		fnInTest := inTestScope || rustHasTestAttr(n)
		if body := n.One(syntax.PartBody); body.Valid() {
			w.walkNode(body, name, fnInTest)
		}
		return
	case syntax.Call:
		if !inTestScope {
			return
		}
		if macroName := rustAssertMacroName(n); macroName != "" {
			args := n.All(syntax.PartArguments)
			constTrue := false
			switch macroName {
			case "assert", "debug_assert":
				if len(args) >= 1 {
					constTrue = isConstantTrue("rs", argValue(args[0]), hasNonLiteralArg(args[1:]))
				}
			case "assert_eq", "debug_assert_eq":
				if len(args) >= 2 {
					constTrue = literalEqual("rs", argValue(args[0]), argValue(args[1]))
				}
			case "assert_ne", "debug_assert_ne":
				if len(args) >= 2 {
					constTrue = literalNotEqual("rs", argValue(args[0]), argValue(args[1]))
				}
			}
			*w.out = append(*w.out, Check{
				Path:         w.tree.Path(),
				Function:     fnName,
				Span:         n.Span(),
				Text:         w.tree.Source(n.Span()),
				Library:      "std",
				Language:     "rs",
				ConstantTrue: constTrue,
			})
			return
		}
	}
	for _, ch := range n.Children() {
		w.walkNode(ch, fnName, inTestScope)
	}
}

func rustCfgIncludesTest(branch syntax.Node) bool {
	for _, arm := range branch.All(syntax.PartArms) {
		testNode := arm.One(syntax.PartTest)
		if !testNode.Valid() {
			continue
		}
		src := branch.Tree().Source(testNode.Span())
		if src == "test" || strings.Contains(src, "test)") || strings.Contains(src, "(test") || strings.Contains(src, " test") {
			return true
		}
	}
	return false
}

func rustHasTestAttr(fn syntax.Node) bool {
	for _, ann := range fn.All(syntax.PartAnnotations) {
		val := ann.One(syntax.PartValue)
		if !val.Valid() {
			continue
		}
		target := val
		if val.Kind() == syntax.Call {
			target = val.One(syntax.PartCallee)
		}
		if !target.Valid() {
			continue
		}
		var name string
		if target.Kind() == syntax.Name {
			name = target.Name()
		} else if target.Kind() == syntax.Member {
			if n := target.One(syntax.PartName); n.Valid() {
				name = n.Name()
			}
		}
		switch name {
		case "test", "rstest", "bench":
			return true
		}
	}
	return false
}

func rustAssertMacroName(call syntax.Node) string {
	if call.Attr(syntax.AttrForm) != "macro" {
		return ""
	}
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return ""
	}
	var name string
	if callee.Kind() == syntax.Name {
		name = callee.Name()
	} else if callee.Kind() == syntax.Member {
		if n := callee.One(syntax.PartName); n.Valid() {
			name = n.Name()
		}
	}
	switch name {
	case "assert", "assert_eq", "assert_ne", "debug_assert", "debug_assert_eq", "debug_assert_ne":
		return name
	default:
		return ""
	}
}
