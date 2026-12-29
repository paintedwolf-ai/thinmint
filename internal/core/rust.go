package core

import (
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extractRustChecks walks one Rust file and recognizes built-in assert macros
// (`assert!`, `assert_eq!`, `assert_ne!`, and `debug_assert*` variants).
func extractRustChecks(tree *syntax.Tree) []Check {
	root := tree.Root()
	var out []Check
	w := &rustWalker{
		tree: tree,
		out:  &out,
	}
	w.walkNode(root, "")
	return out
}

type rustWalker struct {
	tree *syntax.Tree
	out  *[]Check
}

func (w *rustWalker) walkNode(n syntax.Node, fnName string) {
	if !n.Valid() {
		return
	}
	switch n.Kind() {
	case syntax.Function:
		name := n.Name()
		if body := n.One(syntax.PartBody); body.Valid() {
			w.walkNode(body, name)
		}
		return
	case syntax.Call:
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
		w.walkNode(ch, fnName)
	}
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
