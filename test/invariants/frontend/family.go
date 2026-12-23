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
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
		Exempt: []invariants.Exemption{
			{Key: "internal/engine", Reason: "LC07: A type check compares the surface name to read the word of a type and to tell whether a truth value is a number."},
			{Key: "internal/graph", Reason: "LC07: Lowering and support compare surface names instead of reading language rules."},
		},
		Anchors: []invariants.Anchor{
			invariants.Package("internal/graph"),
			invariants.Package("internal/engine"),
		},
		Check: checkSurfaceBranches,
	},
	{
		Name:  "table-links-are-not-interpreted",
		Claim: "Go code compares with no name that joins framework tables, and with an operand role only by its constant, so a new framework needs rows and no code.",
		Exempt: []invariants.Exemption{
			{Key: "internal/graph", Reason: "LC07: Lowering chooses behavior by the role that joins two tables."},
		},
		Anchors: []invariants.Anchor{
			invariants.Decl("internal/graph/frameworks", "Binding"),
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

// comparisons visits each constant string that a file compares with another
// expression, in a condition or a switch.
func comparisons(p *snib.TypedPackage, file *ast.File, visit func(constant ast.Expr, value string, other ast.Expr)) {
	pair := func(a, b ast.Expr) {
		if value, ok := constString(p, a); ok {
			visit(a, value, b)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				pair(n.X, n.Y)
				pair(n.Y, n.X)
			}
		case *ast.SwitchStmt:
			for _, stmt := range n.Body.List {
				for _, value := range stmt.(*ast.CaseClause).List {
					if n.Tag != nil {
						pair(value, n.Tag)
					}
				}
			}
		}
		return true
	})
}

func surfaceNames(r *invariants.Run) map[string]bool {
	surfaces := map[string]bool{}
	for _, s := range graph.Surfaces() {
		surfaces[s.Name] = true
	}
	r.Expect(len(surfaces), "registered surfaces")
	return surfaces
}

func checkSurfaceBranches(r *invariants.Run) {
	surfaces := surfaceNames(r)
	files := 0
	for _, p := range r.TypedPackages("internal") {
		for i, f := range p.Files {
			files++
			comparisons(p, p.Syntax()[i], func(constant ast.Expr, value string, _ ast.Expr) {
				if surfaces[value] {
					r.ReportAt(constant.Pos(), path.Dir(f.Rel), "code compares a value with the surface name %q", value)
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
	named, ok := c.Type().(*types.Named)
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
					r.ReportAt(pos, path.Dir(f.Rel), "code interprets the table role %q", value)
				}
			}
			comparisons(p, p.Syntax()[i], func(constant ast.Expr, value string, other ast.Expr) {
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
			var block ast.Node
			ast.Inspect(p.Syntax()[i], func(n ast.Node) bool {
				if d, ok := n.(ast.Decl); ok {
					block = nil
					if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
						block = g
					}
				}
				made, ok := n.(ast.Expr)
				if !ok || !makesReason(p, made) {
					return true
				}
				reasons++
				switch {
				case !slices.Contains(assuming, home):
					r.ReportAt(made.Pos(), home, "a package that may not assume makes a reason for it")
				case block == nil || made.Pos() >= block.End():
					r.ReportAt(made.Pos(), home, "a reason to assume is not in the list of its package")
				case !blocks[block] && len(blocks) > 0:
					r.ReportAt(made.Pos(), home, "a second list of reasons to assume")
				default:
					blocks[block] = true
				}
				return false
			})
		}
	}
	r.Expect(reasons, "reasons to assume")
}

// makesReason reports whether an expression makes a value of the type of
// reasons, by a text or a conversion. A name only passes one on.
func makesReason(p *snib.TypedPackage, expr ast.Expr) bool {
	switch x := expr.(type) {
	case *ast.BasicLit, *ast.BinaryExpr:
	case *ast.CallExpr:
		if !p.Info.Types[x.Fun].IsType() {
			return false
		}
	default:
		return false
	}
	named, ok := p.Info.Types[expr].Type.(*types.Named)
	if !ok || named.Obj().Name() != "Assumes" || named.Obj().Pkg() == nil || !strings.HasSuffix(named.Obj().Pkg().Path(), resolver) {
		return false
	}
	value := p.Info.Types[expr].Value
	return value == nil || constant.StringVal(value) != ""
}
