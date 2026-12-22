// Package architecture holds invariants that keep detectors out of Go and
// enforce clean package boundaries.
package architecture

import (
	"go/ast"
	"go/types"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var allowedCheckFields = map[string]bool{
	"CallSite": true,
	"Fatal":    true,
	"Caught":   true,
	"State":    true,
	"Span":     true,
	"Kind":     true,
	"Expr":     true,
	"Variant":  true,
	"Operands": true,
	"Controls": true,
	"Message":  true,
	"Original": true,
}

var forbiddenAdapterIdentNames = map[string]bool{
	"Severity":   true,
	"Priority":   true,
	"ClaimClass": true,
	"Advice":     true,
	"Finding":    true,
}

// Family is the architecture invariant table.
var Family = invariants.Family{
	Name: "architecture",
	Invariants: []invariants.Invariant{
		{
			Name: "package-boundaries",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/graph"),
				invariants.Package("internal/query"),
				invariants.Package("internal/engine"),
			},
			Exempt: []invariants.Exemption{
				{
					Key:    "internal/graph/frameworks/frameworks.go:internal/query",
					Reason: "FM02: frameworks.Load currently reuses query.Load for YAML/JSON file reading",
				},
			},
			Check: func(r *invariants.Run) {
				enginePkg := r.Go().Pkg("internal/engine")
				queryPkg := r.Go().Pkg("internal/query")
				graphPkg := r.Go().Pkg("internal/graph")

				for _, f := range r.GoFiles(invariants.Production, "internal/graph") {
					if f.Imports(enginePkg) && !r.Exempt(f.Rel+":internal/engine") {
						r.Report("%s: internal/graph must not import internal/engine", f.Rel)
					}
					if f.Imports(queryPkg) && !r.Exempt(f.Rel+":internal/query") {
						r.Report("%s: internal/graph must not import internal/query", f.Rel)
					}
				}
				for _, f := range r.GoFiles(invariants.Production, "internal/query") {
					if f.Imports(enginePkg) && !r.Exempt(f.Rel+":internal/engine") {
						r.Report("%s: internal/query must not import internal/engine", f.Rel)
					}
					if f.Imports(graphPkg) && !r.Exempt(f.Rel+":internal/graph") {
						r.Report("%s: internal/query must not import internal/graph", f.Rel)
					}
				}
			},
		},
		{
			Name: "no-detector-ids-in-go",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/engine"),
				invariants.Package("internal/graph"),
			},
			Check: func(r *invariants.Run) {
				plan := invariants.Catalog(r.Corpus)
				ruleIDs := make(map[string]bool, len(plan.Rules))
				for _, rule := range plan.Rules {
					if rule.ID != "" {
						ruleIDs[rule.ID] = true
					}
				}
				r.Expect(len(ruleIDs), "bundled rule IDs")

				for _, f := range r.GoFiles(invariants.Production, ".") {
					invariants.StringLits(f.Syntax(), func(lit *ast.BasicLit, value string) {
						if ruleIDs[value] {
							key := f.Site(lit.Pos()) + ":" + value
							if !r.Exempt(key) {
								r.ReportAt(lit.Pos(), "production Go references bundled rule ID %q", value)
							}
						}
					})
				}
			},
		},
		{
			Name: "adapters-emit-no-findings-or-severity",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/graph"),
			},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, "internal/graph") {
					ast.Inspect(f.Syntax(), func(n ast.Node) bool {
						switch node := n.(type) {
						case *ast.TypeSpec:
							if forbiddenAdapterIdentNames[node.Name.Name] && !r.Exempt(f.Rel+":type:"+node.Name.Name) {
								r.ReportAt(node.Name.Pos(), "adapter declares forbidden finding/severity type %s", node.Name.Name)
							}
						case *ast.Field:
							for _, name := range node.Names {
								if forbiddenAdapterIdentNames[name.Name] && !r.Exempt(f.Rel+":field:"+name.Name) {
									r.ReportAt(name.Pos(), "adapter declares forbidden finding/severity field %s", name.Name)
								}
							}
						}
						return true
					})
				}
			},
		},
		{
			Name: "adapter-fields-are-model-fields",
			Anchors: []invariants.Anchor{
				invariants.Decl("internal/graph", "Check"),
			},
			Exempt: []invariants.Exemption{
				{Key: "Check.Inert", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.Idle", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.Unsettled", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.BroadFailure", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.AmbiguousFailure", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.CompetingFailure", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.CompetingFailureLabel", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.Bare", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
			},
			Check: func(r *invariants.Run) {
				decl := r.Declaration("internal/graph", "Check")
				ts, ok := decl.Node.(*ast.TypeSpec)
				if !ok {
					r.Fatalf("internal/graph.Check is not a TypeSpec")
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok || st.Fields == nil {
					r.Fatalf("internal/graph.Check is not a struct")
				}
				checked := 0
				for _, field := range st.Fields.List {
					if len(field.Names) == 0 {
						name := invariants.TypeName(field.Type)
						if name != "" {
							checked++
							if !allowedCheckFields[name] && !r.Exempt("Check."+name) {
								r.ReportAt(field.Pos(), "Check embeds non-model field %s", name)
							}
						}
						continue
					}
					for _, name := range field.Names {
						if !name.IsExported() {
							continue
						}
						checked++
						if !allowedCheckFields[name.Name] && !r.Exempt("Check."+name.Name) {
							r.ReportAt(name.Pos(), "Check declares non-model field %s", name.Name)
						}
					}
				}
				r.Expect(checked, "exported fields on graph.Check")
			},
		},
		{
			Name: "reports-do-not-branch-on-rule-id",
			Anchors: []invariants.Anchor{
				invariants.GoPath("main.go"),
				invariants.GoPath("output_views.go"),
			},
			Check: func(r *invariants.Run) {
				for _, rel := range []string{"main.go", "output_views.go"} {
					f := r.GoFile(rel)
					ast.Inspect(f.Syntax(), func(n ast.Node) bool {
						switch node := n.(type) {
						case *ast.BinaryExpr:
							if strings.HasSuffix(f.Source(r.Go(), node.X), ".Rule.ID") ||
								strings.HasSuffix(f.Source(r.Go(), node.Y), ".Rule.ID") {
								if _, ok := invariants.StringLit(node.X); ok {
									r.ReportAt(node.Pos(), "report branches on literal Rule.ID")
								}
								if _, ok := invariants.StringLit(node.Y); ok {
									r.ReportAt(node.Pos(), "report branches on literal Rule.ID")
								}
							}
						case *ast.SwitchStmt:
							if node.Tag != nil && strings.HasSuffix(f.Source(r.Go(), node.Tag), ".Rule.ID") {
								r.ReportAt(node.Pos(), "report switches on Rule.ID")
							}
						}
						return true
					})
				}
			},
		},
		{
			Name: "single-owner-parser-and-yaml-imports",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/graph"),
				invariants.Package("internal/query"),
				invariants.Package("internal/engine"),
			},
			Check: func(r *invariants.Run) {
				checkedFiles := 0
				for _, f := range r.GoFiles(invariants.Production, ".") {
					if strings.HasPrefix(f.Rel, "test/") {
						continue
					}
					checkedFiles++
					inQueryOrDocload := strings.HasPrefix(f.Rel, "internal/query/") || strings.HasPrefix(f.Rel, "internal/docload/")
					inGraph := strings.HasPrefix(f.Rel, "internal/graph/")
					for _, imp := range f.Syntax().Imports {
						path := strings.Trim(imp.Path.Value, `"`)
						if isYAMLModule(path) && !inQueryOrDocload && !r.Exempt(f.Rel+":yaml:"+path) {
							r.ReportAt(imp.Pos(), "%s: competing YAML decoder import %q outside internal/query or internal/docload", f.Rel, path)
						}
						if isTreeSitterModule(path) && !inGraph && !r.Exempt(f.Rel+":treesitter:"+path) {
							r.ReportAt(imp.Pos(), "%s: competing tree-sitter parser import %q outside internal/graph", f.Rel, path)
						}
					}
				}
				r.Expect(checkedFiles, "production Go files checked for module ownership")
			},
		},
		{
			Name: "single-owner-registry-construction",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/query"),
				invariants.Package("internal/engine"),
			},
			Check: func(r *invariants.Run) {
				queryPkg := r.Go().Pkg("internal/query")
				enginePkg := r.Go().Pkg("internal/engine")
				pkgs := r.TypedPackages(".")
				examinedConsumers := 0
				for _, pkg := range pkgs {
					if pkg.Path == enginePkg {
						continue
					}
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
								if isQueryRegistry(pkg.Info.TypeOf(node), queryPkg, false) && !r.Exempt(f.Site(node.Pos())+":query.Registry") {
									r.ReportAt(node.Pos(), "%s: unauthorized construction of query.Registry outside internal/engine", f.Rel)
								}
							case *ast.CallExpr:
								if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "new" {
									if res := r.ResolveIdent(f, id); res.Kind == invariants.NotAReference && res.NotRef == invariants.NotRefBuiltin {
										if isQueryRegistry(pkg.Info.TypeOf(node), queryPkg, true) && !r.Exempt(f.Site(node.Pos())+":query.Registry") {
											r.ReportAt(node.Pos(), "%s: unauthorized new(query.Registry) outside internal/engine", f.Rel)
										}
									}
								}
							case *ast.ValueSpec:
								if node.Type != nil && len(node.Values) == 0 && isQueryRegistry(pkg.Info.TypeOf(node.Type), queryPkg, false) && !r.Exempt(f.Site(node.Pos())+":query.Registry") {
									r.ReportAt(node.Pos(), "%s: unauthorized zero-value query.Registry declaration outside internal/engine", f.Rel)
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
			},
		},
	},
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

func isYAMLModule(path string) bool {
	return path == "go.yaml.in/yaml/v4" || strings.HasPrefix(path, "go.yaml.in/yaml/v4/") ||
		path == "gopkg.in/yaml.v3" || strings.HasPrefix(path, "gopkg.in/yaml.v3/")
}

func isTreeSitterModule(path string) bool {
	return path == "github.com/tree-sitter/go-tree-sitter" ||
		strings.HasPrefix(path, "github.com/tree-sitter/") ||
		strings.HasPrefix(path, "github.com/tree-sitter-grammars/") ||
		strings.HasPrefix(path, "github.com/alex-pinkus/tree-sitter-swift/") ||
		path == "github.com/smacker/go-tree-sitter" ||
		strings.HasPrefix(path, "github.com/smacker/go-tree-sitter/")
}
