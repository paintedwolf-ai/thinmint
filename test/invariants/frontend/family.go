// Package frontend holds invariants that keep language knowledge in the places
// docs/frontend.md gives it.
package frontend

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

// joinFields connect one table to another by a name that the author of a table
// invents. Only tables give it meaning. The role of an operand is one of a closed
// set, which code may ask for by its constants.
var joinFields = []string{"role", "chain", "group", "matcher", "yields"}

// Family is the front-end invariant table.
var Family = invariants.Family{Name: "frontend", Invariants: []invariants.Invariant{
	{
		Name:  "code-does-not-branch-on-a-surface",
		Claim: "Go code compares no value with a surface name, so a difference between languages is a declared rule every stage reads the same way.",
		Anchors: []invariants.Anchor{
			invariants.Package("internal/graph"),
			invariants.Package("internal/engine"),
		},
		Check: checkSurfaceBranches,
	},
	{
		Name:  "table-links-are-not-interpreted",
		Claim: "Go code compares with no name that joins framework tables, and with an operand role only by its constant, so a new framework needs rows and no code.",
		Anchors: []invariants.Anchor{
			invariants.Decl("internal/frameworks", "Set"),
		},
		Check: checkJoinNames,
	},
	{
		Name:    "assumptions-are-listed",
		Claim:   "Only the packages that docs/frontend.md names make assumptions, and each lists its reasons in one block, so a reader finds every reason that an answer can rest on.",
		Anchors: []invariants.Anchor{invariants.Decl(resolver, "Assumes")},
		Check:   checkAssumptions,
	},
}}

const resolver = "internal/syntax/resolve"

// assuming are the packages that may assume.
var assuming = []string{resolver, "internal/graph/checks", "internal/graph/lifecycle"}

// constString returns the value of a constant string expression, named or not.
func constString(p *snib.TypedPackage, expr ast.Expr) (string, bool) {
	value := p.Info.Types[expr].Value
	if value == nil || value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(value), true
}

// calleeFunc resolves the *types.Func called by call, unwrapping generic
// instantiations and parentheses.
func calleeFunc(p *snib.TypedPackage, call *ast.CallExpr) *types.Func {
	var id *ast.Ident
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		id = fun
	case *ast.SelectorExpr:
		id = fun.Sel
	case *ast.IndexExpr:
		return calleeFunc(p, &ast.CallExpr{Fun: fun.X})
	case *ast.IndexListExpr:
		return calleeFunc(p, &ast.CallExpr{Fun: fun.X})
	default:
		return nil
	}
	fn, _ := p.Info.Uses[id].(*types.Func)
	return fn
}

// comparisons visits each constant string that a file compares with another
// expression, in a condition, switch, strings.EqualFold, slices.Contains, or
// map-literal lookup against a non-constant key.
func comparisons(p *snib.TypedPackage, file *ast.File, visit func(constant ast.Expr, value string, other ast.Expr, fold bool)) {
	pair := func(a, b ast.Expr, fold bool) {
		if value, ok := constString(p, a); ok {
			visit(a, value, b, fold)
		}
	}
	nonConst := func(expr ast.Expr) bool {
		_, ok := constString(p, expr)
		return !ok
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				pair(n.X, n.Y, false)
				pair(n.Y, n.X, false)
			}
		case *ast.SwitchStmt:
			for _, stmt := range n.Body.List {
				for _, value := range stmt.(*ast.CaseClause).List {
					if n.Tag != nil {
						pair(value, n.Tag, false)
					}
				}
			}
		case *ast.CallExpr:
			fn := calleeFunc(p, n)
			if fn == nil || fn.Pkg() == nil || len(n.Args) != 2 {
				return true
			}
			switch {
			case fn.Pkg().Path() == "strings" && fn.Name() == "EqualFold":
				if nonConst(n.Args[1]) {
					pair(n.Args[0], n.Args[1], true)
				}
				if nonConst(n.Args[0]) {
					pair(n.Args[1], n.Args[0], true)
				}
			case fn.Pkg().Path() == "slices" && fn.Name() == "Contains":
				if nonConst(n.Args[1]) {
					if lit, ok := ast.Unparen(n.Args[0]).(*ast.CompositeLit); ok {
						t := p.Info.TypeOf(lit)
						if t != nil {
							switch t.Underlying().(type) {
							case *types.Slice, *types.Array:
								for _, elt := range lit.Elts {
									if kv, ok := elt.(*ast.KeyValueExpr); ok {
										elt = kv.Value
									}
									pair(elt, n.Args[1], false)
								}
							}
						}
					}
				}
				if nonConst(n.Args[0]) {
					pair(n.Args[1], n.Args[0], false)
				}
			}
		case *ast.IndexExpr:
			if nonConst(n.Index) {
				if lit, ok := ast.Unparen(n.X).(*ast.CompositeLit); ok {
					if t := p.Info.TypeOf(lit); t != nil {
						if _, isMap := t.Underlying().(*types.Map); isMap {
							for _, elt := range lit.Elts {
								if kv, ok := elt.(*ast.KeyValueExpr); ok {
									pair(kv.Key, n.Index, false)
								}
							}
						}
					}
				}
			}
		}
		return true
	})
}

func surfaceNames(r *invariants.Run) map[string]bool {
	surfaces := map[string]bool{}
	for _, s := range language.Surfaces() {
		surfaces[s.Name] = true
	}
	r.Expect(len(surfaces), "registered surfaces")
	return surfaces
}

func checkSurfaceBranches(r *invariants.Run) {
	surfaces := surfaceNames(r)
	matchesSurface := func(value string, fold bool) bool {
		if surfaces[value] {
			return true
		}
		if !fold {
			return false
		}
		for name := range surfaces {
			if strings.EqualFold(name, value) {
				return true
			}
		}
		return false
	}
	files := 0
	for _, p := range r.TypedPackages("internal") {
		for i, f := range p.Files {
			files++
			comparisons(p, p.Syntax()[i], func(constant ast.Expr, value string, _ ast.Expr, fold bool) {
				if matchesSurface(value, fold) {
					r.ReportAt(constant.Pos(), invariants.ID{Call: "surface_branches", Finding: "surface_comparison", Key: path.Dir(f.Rel)}, "code compares a value with the surface name %q", value)
				}
			})
		}
	}
	r.Expect(files, "production files")
}

// isRole reports whether an expression names a declared constant of type Role.
func isRole(p *snib.TypedPackage, expr ast.Expr) bool {
	var id *ast.Ident
	switch x := ast.Unparen(expr).(type) {
	case *ast.Ident:
		id = x
	case *ast.SelectorExpr:
		id = x.Sel
	default:
		return false
	}
	c, ok := p.Info.Uses[id].(*types.Const)
	if !ok {
		return false
	}
	named, ok := types.Unalias(c.Type()).(*types.Named)
	return ok && named.Obj().Name() == "Role" && strings.HasSuffix(named.Obj().Pkg().Path(), "internal/frameworks")
}

func checkJoinNames(r *invariants.Run) {
	surfaces := surfaceNames(r)
	joins := func(expr ast.Expr) bool {
		if call, ok := expr.(*ast.CallExpr); ok {
			expr = call.Fun
		}
		name := ""
		switch x := expr.(type) {
		case *ast.Ident:
			name = x.Name
		case *ast.SelectorExpr:
			name = x.Sel.Name
		}
		return slices.Contains(joinFields, strings.ToLower(name))
	}
	files := 0
	for _, p := range r.TypedPackages("internal/graph") {
		for i, f := range p.Files {
			files++
			report := func(pos token.Pos, value string) {
				if value != "" {
					r.ReportAt(pos, invariants.ID{Call: "table_links", Finding: "interpreted_role", Key: path.Dir(f.Rel)}, "code interprets the table role %q", value)
				}
			}
			comparisons(p, p.Syntax()[i], func(constant ast.Expr, value string, other ast.Expr, _ bool) {
				if joins(other) && !isRole(p, constant) {
					report(constant.Pos(), value)
				}
			})
			ast.Inspect(p.Syntax()[i], func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && joins(call) {
					for _, arg := range call.Args {
						if value, ok := constString(p, arg); ok && !surfaces[value] {
							report(arg.Pos(), value)
						}
					}
				}
				return true
			})
		}
	}
	r.Expect(files, "graph files")
}

func checkAssumptions(r *invariants.Run) {
	reasons := 0
	for _, p := range r.TypedPackages("internal") {
		blocks := map[ast.Node]bool{} // of constants that are reasons
		for i, f := range p.Files {
			home := path.Dir(f.Rel)
			for _, decl := range p.Syntax()[i].Decls {
				var block ast.Node
				if g, ok := decl.(*ast.GenDecl); ok && g.Tok == token.CONST {
					block = g
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					made, ok := n.(ast.Expr)
					if !ok || !makesReason(p, made) {
						return true
					}
					reasons++
					switch {
					case !slices.Contains(assuming, home):
						r.ReportAt(made.Pos(), invariants.ID{Call: "assumptions", Finding: "disallowed_package", Key: home}, "a package that may not assume makes a reason for it")
					case block == nil || made.Pos() >= block.End():
						r.ReportAt(made.Pos(), invariants.ID{Call: "assumptions", Finding: "unlisted_reason", Key: home}, "a reason to assume is not in the list of its package")
					case !blocks[block] && len(blocks) > 0:
						r.ReportAt(made.Pos(), invariants.ID{Call: "assumptions", Finding: "duplicate_list", Key: home}, "a second list of reasons to assume")
					default:
						blocks[block] = true
					}
					return false
				})
			}
		}
	}
	r.Expect(reasons, "reasons to assume")
}

// makesReason reports whether an expression makes a value of the type of
// reasons, by a text or a conversion. A name only passes one on.
func makesReason(p *snib.TypedPackage, expr ast.Expr) bool {
	switch x := expr.(type) {
	case *ast.BasicLit, *ast.BinaryExpr:
	case *ast.Ident:
		c, ok := p.Info.Uses[x].(*types.Const)
		if !ok {
			return false
		}
		basic, ok := c.Type().(*types.Basic)
		if !ok || basic.Info()&types.IsUntyped == 0 {
			return false
		}
	case *ast.SelectorExpr:
		c, ok := p.Info.Uses[x.Sel].(*types.Const)
		if !ok {
			return false
		}
		basic, ok := c.Type().(*types.Basic)
		if !ok || basic.Info()&types.IsUntyped == 0 {
			return false
		}
	case *ast.CallExpr:
		if !p.Info.Types[x.Fun].IsType() {
			return false
		}
	default:
		return false
	}
	named, ok := types.Unalias(p.Info.Types[expr].Type).(*types.Named)
	if !ok || named.Obj().Name() != "Assumes" || named.Obj().Pkg() == nil || !strings.HasSuffix(named.Obj().Pkg().Path(), resolver) {
		return false
	}
	value := p.Info.Types[expr].Value
	return value == nil || constant.StringVal(value) != ""
}
