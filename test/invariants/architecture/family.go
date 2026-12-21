// Package architecture holds invariants that keep detectors out of Go and
// enforce clean package boundaries.
package architecture

import (
	"go/ast"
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
			Name: "single-source-of-truth-owners",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/graph"),
				invariants.Package("internal/query"),
				invariants.Package("internal/engine"),
			},
			Check: func(r *invariants.Run) {
				checked := 0
				for _, f := range r.GoFiles(invariants.Production, ".") {
					checked++
					inQueryOrDocload := strings.HasPrefix(f.Rel, "internal/query/") || strings.HasPrefix(f.Rel, "internal/docload/")
					inGraph := strings.HasPrefix(f.Rel, "internal/graph/")
					inQuery := strings.HasPrefix(f.Rel, "internal/query/")
					inEngine := strings.HasPrefix(f.Rel, "internal/engine/")

					for _, imp := range f.Syntax().Imports {
						path := strings.Trim(imp.Path.Value, `"`)
						if isYAMLImport(path) && !inQueryOrDocload && !r.Exempt(f.Rel+":yaml:"+path) {
							r.ReportAt(imp.Pos(), "%s: competing YAML decoder import %q outside internal/query or internal/docload", f.Rel, path)
						}
						if isTreeSitterImport(path) && !inGraph && !r.Exempt(f.Rel+":treesitter:"+path) {
							r.ReportAt(imp.Pos(), "%s: competing tree-sitter parser import %q outside internal/graph", f.Rel, path)
						}
					}

					for _, decl := range f.Syntax().Decls {
						switch d := decl.(type) {
						case *ast.FuncDecl:
							if d.Recv != nil {
								continue
							}
							if d.Name.Name == "Compile" && !inQuery && !r.Exempt(f.Rel+":func:Compile") {
								r.ReportAt(d.Pos(), "%s: competing top-level Compile outside internal/query", f.Rel)
							}
							if d.Name.Name == "Registry" && !inEngine && !r.Exempt(f.Rel+":func:Registry") {
								r.ReportAt(d.Pos(), "%s: competing top-level Registry outside internal/engine", f.Rel)
							}
						case *ast.GenDecl:
							for _, spec := range d.Specs {
								ts, ok := spec.(*ast.TypeSpec)
								if !ok {
									continue
								}
								if ts.Name.Name == "Plan" && !inQuery && !r.Exempt(f.Rel+":type:Plan") {
									r.ReportAt(ts.Pos(), "%s: competing Plan type outside internal/query", f.Rel)
								}
							}
						}
					}
				}
				r.Expect(checked, "production Go files checked for single-source-of-truth ownership")
			},
		},
	},
}

func isYAMLImport(path string) bool {
	return strings.HasPrefix(path, "go.yaml.in/yaml/") || strings.HasPrefix(path, "gopkg.in/yaml.")
}

func isTreeSitterImport(path string) bool {
	return strings.HasPrefix(path, "github.com/tree-sitter/") ||
		strings.HasPrefix(path, "github.com/tree-sitter-grammars/") ||
		strings.Contains(path, "/tree-sitter-")
}
