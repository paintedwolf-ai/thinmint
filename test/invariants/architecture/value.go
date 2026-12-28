package architecture

import (
	"go/ast"
	"go/types"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

func checkValueWriters(r *invariants.Run) {
	graph := r.TypedPackage("internal/graph").Types
	value, ok := graph.Scope().Lookup("Value").(*types.TypeName)
	if !ok {
		r.Fatalf("expected graph.Value to be a type")
	}
	missing := make(map[types.Object]string)
	seen := make(map[*types.Named]bool)
	var collect func(types.Type)
	collect = func(t types.Type) {
		t = types.Unalias(t)
		if ptr, ok := t.(*types.Pointer); ok {
			t = types.Unalias(ptr.Elem())
		}
		named, ok := t.(*types.Named)
		if !ok || named.Obj().Pkg() != graph || seen[named] {
			return
		}
		seen[named] = true
		st, ok := named.Underlying().(*types.Struct)
		if !ok {
			return
		}
		for i := range st.NumFields() {
			field := st.Field(i)
			if field.Embedded() {
				collect(field.Type())
			} else if field.Name() != "_" {
				missing[field] = named.Obj().Name() + "." + field.Name()
			}
		}
	}
	collect(value.Type())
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
		r.ReportAt(field.Pos(), invariants.ID{Call: "value_writers", Finding: "missing_writer", Key: key}, "graph.%s has no direct production writer", key)
	}
}
