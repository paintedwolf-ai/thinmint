package syntax

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
)

// goNewValue reads new(value), where the grammar accepts only a type. The file
// is parsed again with another name for each such new, which makes it a common
// call. Names are read from the source as it is.
func goNewValue(c *converter, it item, _ groups, rest *rule) []*Draft {
	if c.top != nil {
		c.top = nil // only once
		if source := goCommonCalls(it.node, c.source); source != nil {
			if again, err := c.parse(source); err == nil {
				for _, k := range it.kids {
					k.node.read = true
				}
				c.root = again.node
				return c.convert(again)
			}
		}
		if it.node.IsError() {
			return c.convert(it)
		}
	}
	cases := c.kinds[c.grammar.root].Cases[1:]
	r := cases[slices.IndexFunc(cases, func(x *rule) bool { return c.holds(it, x.When) })]
	if r.Escape != "" {
		return escapeNamed(r.Escape)(c, it, r.Given, rest)
	}
	return c.plain(it, r)
}

// goCommonCalls returns source with a common name instead of new before each
// argument that is no type, or nil if there is none.
func goCommonCalls(root *node, source []byte) []byte {
	if !root.HasError() {
		return nil
	}
	files := token.NewFileSet()
	// It gives what it could read of a file with errors.
	f, _ := parser.ParseFile(files, "", source, parser.SkipObjectResolution|parser.AllErrors)
	if f == nil {
		return nil
	}
	var out []byte
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 || goCanBeType(call.Args[0]) {
			return true
		}
		if name, ok := call.Fun.(*ast.Ident); ok && name.Name == "new" {
			if out == nil {
				out = slices.Clone(source)
			}
			copy(out[files.File(name.Pos()).Offset(name.Pos()):], "neW")
		}
		return true
	})
	return out
}

// goCanBeType reports whether an expression has the form of a type.
func goCanBeType(x ast.Expr) bool {
	switch x := x.(type) {
	case *ast.Ident, *ast.ArrayType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.StructType:
		return true
	case *ast.ParenExpr:
		return goCanBeType(x.X)
	case *ast.StarExpr:
		return goCanBeType(x.X)
	case *ast.SelectorExpr:
		_, ok := x.X.(*ast.Ident)
		return ok
	case *ast.IndexExpr:
		return goCanBeType(x.X) && goCanBeType(x.Index)
	case *ast.IndexListExpr:
		return goCanBeType(x.X) && !slices.ContainsFunc(x.Indices, func(a ast.Expr) bool { return !goCanBeType(a) })
	}
	return false
}
