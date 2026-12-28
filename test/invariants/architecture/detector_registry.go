package architecture

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

// constStringExpr evaluates Go compile-time constant string expressions via
// go/types (literals, named constants, and constant concatenations). Runtime
// string assembly (such as fmt.Sprintf) is outside static constant folding.
func constStringExpr(p *snib.TypedPackage, e ast.Expr) (string, bool) {
	tv := p.Info.Types[e]
	if tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(tv.Value), true
}

func isStringsHasPrefix(p *snib.TypedPackage, call *ast.CallExpr) bool {
	if len(call.Args) != 2 {
		return false
	}
	var id *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		id = fun
	case *ast.SelectorExpr:
		id = fun.Sel
	default:
		return false
	}
	fn, ok := p.Info.Uses[id].(*types.Func)
	return ok && fn.Pkg() != nil && fn.Pkg().Path() == "strings" && fn.Name() == "HasPrefix"
}

func isDetectorIDPrefix(s string, ruleIDs map[string]bool) bool {
	if len(s) < 2 || s[0] != 'T' || s[1] < '0' || s[1] > '9' {
		return false
	}
	for id := range ruleIDs {
		if strings.HasPrefix(id, s) {
			return true
		}
	}
	return false
}

func checkNoDetectorIDsInGo(r *invariants.Run) {
	plan := invariants.Catalog(r.Corpus)
	ruleIDs := make(map[string]bool, len(plan.Rules))
	for _, rule := range plan.Rules {
		if rule.ID != "" {
			ruleIDs[rule.ID] = true
		}
	}
	r.Expect(len(ruleIDs), "bundled rule IDs")

	checkedFiles := 0
	for _, pkg := range r.TypedPackages(".") {
		for i, f := range pkg.Files {
			if f.IsTest || strings.HasPrefix(f.Rel, "test/") {
				continue
			}
			checkedFiles++
			ast.Inspect(pkg.Syntax()[i], func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.BinaryExpr:
					if node.Op == token.ADD {
						if value, ok := constStringExpr(pkg, node); ok && ruleIDs[value] {
							key := f.Site(node.Pos()) + ":" + value
							r.ReportAt(node.Pos(), invariants.ID{Call: "detector_ids", Finding: "rule_id_concat", Key: key}, "production Go references bundled rule ID %q via constant expression", value)
							return false
						}
					}
				case *ast.BasicLit:
					if value, ok := constStringExpr(pkg, node); ok && ruleIDs[value] {
						key := f.Site(node.Pos()) + ":" + value
						r.ReportAt(node.Pos(), invariants.ID{Call: "detector_ids", Finding: "rule_id_literal", Key: key}, "production Go references bundled rule ID %q", value)
					}
				case *ast.CallExpr:
					if !isStringsHasPrefix(pkg, node) {
						return true
					}
					if prefix, ok := constStringExpr(pkg, node.Args[1]); ok && isDetectorIDPrefix(prefix, ruleIDs) {
						key := f.Site(node.Pos()) + ":" + prefix
						r.ReportAt(node.Pos(), invariants.ID{Call: "detector_ids", Finding: "rule_id_prefix", Key: key}, "production Go dispatches on bundled rule ID prefix %q", prefix)
					}
				}
				return true
			})
		}
	}
	r.Expect(checkedFiles, "production Go files checked for detector IDs")
}

func checkSingleOwnerRegistryConstruction(r *invariants.Run) {
	queryPkg := r.Go().Pkg("internal/query")
	pkgs := r.TypedPackages(".")
	examinedConsumers := 0
	for _, pkg := range pkgs {
		for i, f := range pkg.Files {
			if f.IsTest || strings.HasPrefix(f.Rel, "test/") {
				continue
			}
			fileConsumesRegistry := false
			ast.Inspect(pkg.Syntax()[i], func(n ast.Node) bool {
				if expr, ok := n.(ast.Expr); ok && isQueryRegistry(pkg.Info.TypeOf(expr), queryPkg, true) {
					fileConsumesRegistry = true
				}
				switch node := n.(type) {
				case *ast.CompositeLit:
					if isQueryRegistry(pkg.Info.TypeOf(node), queryPkg, false) {
						r.ReportAt(node.Pos(), invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: f.Site(node.Pos()) + ":query.Registry"}, "%s: unauthorized construction of query.Registry outside Registry", f.Rel)
					}
				case *ast.CallExpr:
					if id, ok := ast.Unparen(node.Fun).(*ast.Ident); ok && id.Name == "new" {
						if name, builtin := r.ResolveIdent(f, id).Builtin(); builtin && name == "new" && isQueryRegistry(pkg.Info.TypeOf(node), queryPkg, true) {
							r.ReportAt(node.Pos(), invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: f.Site(node.Pos()) + ":query.Registry"}, "%s: unauthorized new(query.Registry) outside Registry", f.Rel)
						}
					}
				case *ast.ValueSpec:
					if node.Type != nil && len(node.Values) == 0 && isQueryRegistry(pkg.Info.TypeOf(node.Type), queryPkg, false) {
						r.ReportAt(node.Pos(), invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: f.Site(node.Pos()) + ":query.Registry"}, "%s: unauthorized zero-value query.Registry declaration outside Registry", f.Rel)
					}
				case *ast.AssignStmt:
					for _, lhs := range node.Lhs {
						if isQueryRegistryFieldWrite(pkg, lhs, queryPkg) {
							r.ReportAt(lhs.Pos(), invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: f.Site(lhs.Pos()) + ":query.Registry"}, "%s: unauthorized query.Registry field initialization outside Registry", f.Rel)
						}
					}
				}
				return true
			})
			if fileConsumesRegistry {
				examinedConsumers++
			}
		}
	}
	r.Expect(examinedConsumers, "product files consuming query.Registry")
}

func isQueryRegistry(t types.Type, queryPkg string, allowPointer bool) bool {
	if t == nil {
		return false
	}
	u := types.Unalias(t)
	if allowPointer {
		if ptr, ok := u.(*types.Pointer); ok {
			u = types.Unalias(ptr.Elem())
		}
	}
	named, ok := u.(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return false
	}
	return named.Obj().Pkg().Path() == queryPkg && named.Obj().Name() == "Registry"
}

// isQueryRegistryFieldWrite reports whether lhs writes directly to a field of
// query.Registry (or *query.Registry, including through type aliases or
// promoted embedded fields). Assigning a whole Registry value into a named
// result or an enclosing struct field is not a Registry field write.
func isQueryRegistryFieldWrite(pkg *snib.TypedPackage, lhs ast.Expr, queryPkg string) bool {
	for {
		idx, ok := ast.Unparen(lhs).(*ast.IndexExpr)
		if !ok {
			break
		}
		lhs = idx.X
	}
	sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	selection, ok := pkg.Info.Selections[sel]
	if !ok || selection.Kind() != types.FieldVal {
		return false
	}
	if isQueryRegistry(selection.Recv(), queryPkg, true) {
		return true
	}
	// Walk promoted embedded fields when selection.Index() has depth > 1.
	t := selection.Recv()
	for _, idx := range selection.Index()[:len(selection.Index())-1] {
		u := types.Unalias(t)
		if ptr, ok := u.(*types.Pointer); ok {
			u = types.Unalias(ptr.Elem())
		}
		st, ok := u.Underlying().(*types.Struct)
		if !ok || idx >= st.NumFields() {
			return false
		}
		t = st.Field(idx).Type()
		if isQueryRegistry(t, queryPkg, true) {
			return true
		}
	}
	return false
}
