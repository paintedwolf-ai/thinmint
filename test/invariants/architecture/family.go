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

var allowedTestFields = map[string]bool{
	"DeclarationHash": true,
	"ContextHash":     true,
	"HasWrites":       true,
	"lost":            true,
	"Framework":       true,
	"ReasonSites":     true,
	"ReasonShapes":    true,
	"Span":            true,
	"Name":            true,
	"Lang":            true,
	"Skipped":         true,
	"LenientMark":     true,
	"HasSubtests":     true,
	"Unknowns":        true,
	"Reasons":         true,
	"Dependencies":    true,
	"Checks":          true,
	"Values":          true,
	"Operations":      true,
	"Loops":           true,
	"Paths":           true,
	"Regions":         true,
	"Exits":           true,
	"Parameters":      true,
	"checkOrder":      true,
}

var allowedPathFields = map[string]bool{
	"Guard":         true,
	"Assumptions":   true,
	"Construct":     true,
	"TookThen":      true,
	"Checks":        true,
	"Visits":        true,
	"Operations":    true,
	"Regions":       true,
	"Exits":         true,
	"Successful":    true,
	"CaughtFailure": true,
	"Unknown":       true,
	"Steps":         true,
}

var forbiddenEventFields = map[string]bool{
	"idle":      true,
	"unsettled": true,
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
				{Key: "Check.BroadFailure", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.AmbiguousFailure", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.CompetingFailure", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.CompetingFailureLabel", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
				{Key: "Check.Bare", Reason: "FM03: detector flag to be replaced by role-based primitive facts"},
			},
			Check: func(r *invariants.Run) {
				checkStruct := func(structName string, allowed map[string]bool, requireAll bool) int {
					decl := r.Declaration("internal/graph", structName)
					ts, ok := decl.Node.(*ast.TypeSpec)
					if !ok {
						r.Fatalf("internal/graph.%s is not a TypeSpec", structName)
					}
					st, ok := ts.Type.(*ast.StructType)
					if !ok || st.Fields == nil {
						r.Fatalf("internal/graph.%s is not a struct", structName)
					}
					checked := 0
					for _, field := range st.Fields.List {
						if len(field.Names) == 0 {
							name := invariants.TypeName(field.Type)
							if name != "" {
								checked++
								if !allowed[name] && !r.Exempt(structName+"."+name) {
									r.ReportAt(field.Pos(), "%s embeds non-model field %s", structName, name)
								}
							}
							continue
						}
						for _, name := range field.Names {
							if !requireAll && !name.IsExported() {
								continue
							}
							checked++
							if !allowed[name.Name] && !r.Exempt(structName+"."+name.Name) {
								r.ReportAt(name.Pos(), "%s declares non-model field %s", structName, name.Name)
							}
						}
					}
					return checked
				}

				checked := checkStruct("Check", allowedCheckFields, true)
				r.Expect(checked, "fields on graph.Check")

				// Also reject indirect detector-conclusion storage on Test (e.g.
				// idleChecks, unsettledChecks, failureScopes) and superseded
				// detector flags on internal/graph.event.
				for _, f := range r.GoFiles(invariants.Production, "internal/graph") {
					ast.Inspect(f.Syntax(), func(n ast.Node) bool {
						ts, ok := n.(*ast.TypeSpec)
						if !ok {
							return true
						}
						st, ok := ts.Type.(*ast.StructType)
						if !ok || st.Fields == nil {
							return true
						}
						switch ts.Name.Name {
						case "Test":
							for _, field := range st.Fields.List {
								if len(field.Names) == 0 {
									name := invariants.TypeName(field.Type)
									if name != "" && !allowedTestFields[name] && !r.Exempt("Test."+name) {
										r.ReportAt(field.Pos(), "Test embeds non-model field %s", name)
									}
									continue
								}
								for _, name := range field.Names {
									if !allowedTestFields[name.Name] && !r.Exempt("Test."+name.Name) {
										r.ReportAt(name.Pos(), "Test declares non-model or indirect detector field %s", name.Name)
									}
								}
							}
						case "Path":
							for _, field := range st.Fields.List {
								if len(field.Names) == 0 {
									name := invariants.TypeName(field.Type)
									if name != "" && !allowedPathFields[name] && !r.Exempt("Path."+name) {
										r.ReportAt(field.Pos(), "Path embeds non-model field %s", name)
									}
									continue
								}
								for _, name := range field.Names {
									if !allowedPathFields[name.Name] && !r.Exempt("Path."+name.Name) {
										r.ReportAt(name.Pos(), "Path declares non-model or superseded detector field %s", name.Name)
									}
								}
							}
						case "event":
							for _, field := range st.Fields.List {
								for _, name := range field.Names {
									if forbiddenEventFields[name.Name] && !r.Exempt("event."+name.Name) {
										r.ReportAt(name.Pos(), "event declares superseded detector flag %s", name.Name)
									}
								}
							}
						}
						return true
					})
				}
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
	},
}
