package architecture

import (
	"go/ast"
	"go/types"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

func checkValueWriters(r *invariants.Run) {
	scope := r.TypedPackage("internal/graph").Types.Scope()
	missing := make(map[types.Object]string)
	for _, name := range []string{"Value", "ValueSemantics", "ValueMutation"} {
		obj, ok := scope.Lookup(name).(*types.TypeName)
		if !ok {
			r.Fatalf("expected graph.%s to be a type", name)
		}
		st, ok := obj.Type().Underlying().(*types.Struct)
		if !ok {
			r.Fatalf("expected graph.%s to be a struct", name)
		}
		for i := range st.NumFields() {
			field := st.Field(i)
			if !field.Embedded() && field.Name() != "_" {
				missing[field] = name + "." + field.Name()
			}
		}
	}
	r.Expect(len(missing), "graph value facts")
	for _, pkg := range r.TypedPackages(".") {
		// Promoted fields and keyed literals resolve to the declaration.
		// Copying a whole value or taking an address does not supply a fact.
		write := func(e ast.Expr) {
			if sel, ok := ast.Unparen(e).(*ast.SelectorExpr); ok {
				delete(missing, pkg.Info.Uses[sel.Sel])
			}
		}
		for _, file := range pkg.Syntax() {
			for n := range ast.Preorder(file) {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for _, lhs := range x.Lhs {
						write(lhs)
					}
				case *ast.IncDecStmt:
					write(x.X)
				case *ast.RangeStmt:
					write(x.Key)
					write(x.Value)
				case *ast.KeyValueExpr:
					if id, ok := x.Key.(*ast.Ident); ok {
						delete(missing, pkg.Info.Uses[id])
					}
				}
			}
		}
	}
	for field, key := range missing {
		r.ReportAt(field.Pos(), key, "graph.%s has no direct production writer", key)
	}
}
