// Package architecture holds invariants that keep detectors out of Go and
// enforce clean package boundaries.
package architecture

import (
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var allowedCheckFields = map[string]bool{
	"CallSite":         true,
	"Fatal":            true,
	"Caught":           true,
	"State":            true,
	"Span":             true,
	"Kind":             true,
	"Expr":             true,
	"Variant":          true,
	"ExpectedFailures": true,
	"Operands":         true,
	"Controls":         true,
	"Message":          true,
	"Original":         true,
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
	"Container":       true,
	"Syntax":          true,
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
	"Flows":           true,
	"Parameters":      true,
	"checkOrder":      true,
}

var allowedPathFields = map[string]bool{
	"Guard":       true,
	"Assumptions": true,
	"Construct":   true,
	"TookThen":    true,
	"Checks":      true,
	"Visits":      true,
	"Operations":  true,
	"Regions":     true,
	"Exits":       true,
	"Unknown":     true,
	"Steps":       true,
}

var forbiddenEventFields = map[string]bool{
	"idle":                  true,
	"unsettled":             true,
	"bare":                  true,
	"broadFailure":          true,
	"ambiguousFailure":      true,
	"competingFailure":      true,
	"competingFailureLabel": true,
}

var forbiddenAdapterIdentNames = map[string]bool{
	"Severity":   true,
	"Priority":   true,
	"ClaimClass": true,
	"Advice":     true,
	"Finding":    true,
}

func constStringExpr(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(x.Value)
		if err != nil {
			return "", false
		}
		return v, true
	case *ast.ParenExpr:
		return constStringExpr(x.X)
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		l, lok := constStringExpr(x.X)
		r, rok := constStringExpr(x.Y)
		if !lok || !rok {
			return "", false
		}
		return l + r, true
	default:
		return "", false
	}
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

// layers lists what each front-end package may import from this module, as
// docs/frontend.md gives it.
var layers = map[string][]string{
	"internal/language":         {"internal/docload"},
	"internal/syntax":           {"internal/docload", "internal/language"},
	"internal/syntax/resolve":   {"internal/syntax", "internal/language"},
	"internal/graph":            {},
	"internal/graph/frameworks": {"internal/docload", "internal/syntax", "internal/syntax/resolve"},
	"internal/graph/checks":     {"internal/syntax", "internal/syntax/resolve", "internal/graph/frameworks"},
	"internal/graph/lifecycle":  {"internal/syntax", "internal/syntax/resolve", "internal/graph/frameworks", "internal/graph/checks"},
}

// forbidden covers the packages that layers does not list.
func forbidden(dir, target string) bool {
	in := func(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }
	switch {
	case in(dir, "internal/graph"), in(dir, "internal/index"):
		return in(target, "internal/query") || in(target, "internal/engine")
	case in(dir, "internal/query"):
		return in(target, "internal/graph") || in(target, "internal/engine")
	}
	return false
}

// Family is the architecture invariant table.
var Family = invariants.Family{
	Name: "architecture",
	Invariants: []invariants.Invariant{
		{
			Name:  "package-boundaries",
			Claim: "Each front-end package imports only the stages before it, and graph and query packages import neither each other nor the engine, so each can be read and tested without what uses it.",
			Exempt: []invariants.Exemption{
				{Key: "internal/graph:internal/graph/frameworks", Reason: "LC07: The fact model and its adapters share a package."},
				{Key: "internal/graph:internal/graph/settlement", Reason: "LC07: The fact model and its adapters share a package."},
			},
			Anchors: []invariants.Anchor{
				invariants.Package("internal/graph"),
				invariants.Package("internal/query"),
				invariants.Package("internal/engine"),
			},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, "internal") {
					dir := path.Dir(f.Rel)
					allowed, layered := layers[dir]
					for _, imp := range f.Syntax().Imports {
						target, err := strconv.Unquote(imp.Path.Value)
						r.Must(err)
						target, own := strings.CutPrefix(target, r.Go().Pkg("")+"/")
						if !own {
							continue
						}
						if layered && !slices.Contains(allowed, target) || !layered && forbidden(dir, target) {
							r.ReportAt(imp.Pos(), dir+":"+target, "%s must not import %s", dir, target)
						}
					}
				}
			},
		},
		{
			Name:  "no-detector-ids-in-go",
			Claim: "Go code cannot dispatch on bundled rule IDs, so detectors remain in the catalog.",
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
					ast.Inspect(f.Syntax(), func(n ast.Node) bool {
						switch node := n.(type) {
						case *ast.BinaryExpr:
							if node.Op == token.ADD {
								if value, ok := constStringExpr(node); ok && ruleIDs[value] {
									key := f.Site(node.Pos()) + ":" + value
									r.ReportAt(node.Pos(), key, "production Go references bundled rule ID %q via constant expression", value)
									return false
								}
							}
						case *ast.BasicLit:
							if value, ok := constStringExpr(node); ok && ruleIDs[value] {
								key := f.Site(node.Pos()) + ":" + value
								r.ReportAt(node.Pos(), key, "production Go references bundled rule ID %q", value)
							}
						case *ast.CallExpr:
							sel, ok := node.Fun.(*ast.SelectorExpr)
							if !ok || sel.Sel.Name != "HasPrefix" || len(node.Args) != 2 {
								return true
							}
							if prefix, ok := constStringExpr(node.Args[1]); ok && isDetectorIDPrefix(prefix, ruleIDs) {
								key := f.Site(node.Pos()) + ":" + prefix
								r.ReportAt(node.Pos(), key, "production Go dispatches on bundled rule ID prefix %q", prefix)
							}
						}
						return true
					})
				}
			},
		},
		{
			Name:  "adapters-emit-no-findings-or-severity",
			Claim: "Adapters cannot define findings or severity, so only rules assign outcomes.",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/graph"),
			},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, "internal/graph") {
					ast.Inspect(f.Syntax(), func(n ast.Node) bool {
						switch node := n.(type) {
						case *ast.TypeSpec:
							if forbiddenAdapterIdentNames[node.Name.Name] {
								r.ReportAt(node.Name.Pos(), f.Rel+":type:"+node.Name.Name, "adapter declares forbidden finding/severity type %s", node.Name.Name)
							}
						case *ast.Field:
							for _, name := range node.Names {
								if forbiddenAdapterIdentNames[name.Name] {
									r.ReportAt(name.Pos(), f.Rel+":field:"+name.Name, "adapter declares forbidden finding/severity field %s", name.Name)
								}
							}
						}
						return true
					})
				}
			},
		},
		{
			Name:  "adapter-fields-are-model-fields",
			Claim: "Adapter structures expose only model fields, so language adapters cannot encode detectors.",
			Anchors: []invariants.Anchor{
				invariants.Decl("internal/graph", "Check"),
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
								if !allowed[name] {
									r.ReportAt(field.Pos(), structName+"."+name, "%s embeds non-model field %s", structName, name)
								}
							}
							continue
						}
						for _, name := range field.Names {
							if !requireAll && !name.IsExported() {
								continue
							}
							checked++
							if !allowed[name.Name] {
								r.ReportAt(name.Pos(), structName+"."+name.Name, "%s declares non-model field %s", structName, name.Name)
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
									if name != "" && !allowedTestFields[name] {
										r.ReportAt(field.Pos(), "Test."+name, "Test embeds non-model field %s", name)
									}
									continue
								}
								for _, name := range field.Names {
									if !allowedTestFields[name.Name] {
										r.ReportAt(name.Pos(), "Test."+name.Name, "Test declares non-model or indirect detector field %s", name.Name)
									}
								}
							}
						case "Path":
							for _, field := range st.Fields.List {
								if len(field.Names) == 0 {
									name := invariants.TypeName(field.Type)
									if name != "" && !allowedPathFields[name] {
										r.ReportAt(field.Pos(), "Path."+name, "Path embeds non-model field %s", name)
									}
									continue
								}
								for _, name := range field.Names {
									if !allowedPathFields[name.Name] {
										r.ReportAt(name.Pos(), "Path."+name.Name, "Path declares non-model or superseded detector field %s", name.Name)
									}
								}
							}
						case "event":
							for _, field := range st.Fields.List {
								for _, name := range field.Names {
									if forbiddenEventFields[name.Name] {
										r.ReportAt(name.Pos(), "event."+name.Name, "event declares superseded detector flag %s", name.Name)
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
			Name:  "reports-do-not-branch-on-rule-id",
			Claim: "Report formatting cannot branch on rule IDs, so new detectors use the same renderer.",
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
								if _, ok := invariants.LiteralString(node.X); ok {
									r.ReportAt(node.Pos(), f.Site(node.Pos()), "report branches on literal Rule.ID")
								}
								if _, ok := invariants.LiteralString(node.Y); ok {
									r.ReportAt(node.Pos(), f.Site(node.Pos()), "report branches on literal Rule.ID")
								}
							}
						case *ast.SwitchStmt:
							if node.Tag != nil && strings.HasSuffix(f.Source(r.Go(), node.Tag), ".Rule.ID") {
								r.ReportAt(node.Pos(), f.Site(node.Pos()), "report switches on Rule.ID")
							}
						}
						return true
					})
				}
			},
		},
		{
			Name:  "single-owner-parser-and-yaml-imports",
			Claim: "Only the shared document loader decodes YAML and only internal/syntax imports Tree-sitter, so no other code sees a parser node.",
			Exempt: []invariants.Exemption{
				{Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4", Reason: "permanent: The shared document loader decodes YAML."},
				{Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4/plugin/loaderlimits", Reason: "permanent: The shared document loader limits the cost of decoding YAML."},
				{Key: "internal/graph/adapter_cpp.go:treesitter:github.com/tree-sitter/tree-sitter-cpp/bindings/go", Reason: "LC07: The C++ adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_csharp.go:treesitter:github.com/tree-sitter/tree-sitter-c-sharp/bindings/go", Reason: "LC07: The C# adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_go.go:treesitter:github.com/tree-sitter/tree-sitter-go/bindings/go", Reason: "LC07: The Go adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_java.go:treesitter:github.com/tree-sitter/tree-sitter-java/bindings/go", Reason: "LC07: The Java adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_kotlin.go:treesitter:github.com/tree-sitter-grammars/tree-sitter-kotlin/bindings/go", Reason: "LC07: The Kotlin adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_php.go:treesitter:github.com/tree-sitter/tree-sitter-php/bindings/go", Reason: "LC07: The PHP adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_python.go:treesitter:github.com/tree-sitter/tree-sitter-python/bindings/go", Reason: "LC07: The Python adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_ruby.go:treesitter:github.com/tree-sitter/tree-sitter-ruby/bindings/go", Reason: "LC07: The Ruby adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_rust.go:treesitter:github.com/tree-sitter/tree-sitter-rust/bindings/go", Reason: "LC07: The Rust adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_swift.go:treesitter:github.com/alex-pinkus/tree-sitter-swift/bindings/go", Reason: "LC07: The Swift adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_web.go:treesitter:github.com/tree-sitter/tree-sitter-javascript/bindings/go", Reason: "LC07: The JavaScript adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/adapter_web.go:treesitter:github.com/tree-sitter/tree-sitter-typescript/bindings/go", Reason: "LC07: The TypeScript adapter registers its language grammar until internal/syntax is the only parser."},
				{Key: "internal/graph/parser.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "LC07: The shared parser wraps Tree-sitter nodes and trees until internal/syntax is the only parser."},
				{Key: "internal/graph/settlement/go_settlement.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "LC07: Go settlement resolves syntax nodes for goroutines and channels until internal/syntax is the only parser."},
				{Key: "internal/graph/settlement/go_sync_audit.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "LC07: The Go synchronization check inspects node boundaries until internal/syntax is the only parser."},
				{Key: "internal/graph/settlement/web_promises.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "LC07: Promise settlement follows syntax nodes across web callbacks until internal/syntax is the only parser."},
			},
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
					for _, imp := range f.Syntax().Imports {
						module := strings.Trim(imp.Path.Value, `"`)
						if isYAMLModule(module) {
							r.ReportAt(imp.Pos(), f.Rel+":yaml:"+module, "%s: competing YAML decoder import %q", f.Rel, module)
						}
						if isTreeSitterModule(module) && path.Dir(f.Rel) != "internal/syntax" {
							r.ReportAt(imp.Pos(), f.Rel+":treesitter:"+module, "%s: competing tree-sitter parser import %q", f.Rel, module)
						}
					}
				}
				r.Expect(checkedFiles, "production Go files checked for module ownership")
			},
		},
		{
			Name:  "single-owner-registry-construction",
			Claim: "Only the engine registry constructor builds the query registry, so every adapter shares one definition of facts.",
			Exempt: []invariants.Exemption{
				{Key: "internal/engine/registry.go:Registry:query.Registry", Reason: "permanent: Registry assembles the engine's shared definitions and facts."},
			},
			Anchors: []invariants.Anchor{
				invariants.Package("internal/query"),
				invariants.Package("internal/engine"),
			},
			Check: func(r *invariants.Run) {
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
									r.ReportAt(node.Pos(), f.Site(node.Pos())+":query.Registry", "%s: unauthorized construction of query.Registry outside Registry", f.Rel)
								}
							case *ast.CallExpr:
								if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "new" {
									if name, builtin := r.ResolveIdent(f, id).Builtin(); builtin && name == "new" && isQueryRegistry(pkg.Info.TypeOf(node), queryPkg, true) {
										r.ReportAt(node.Pos(), f.Site(node.Pos())+":query.Registry", "%s: unauthorized new(query.Registry) outside Registry", f.Rel)
									}
								}
							case *ast.ValueSpec:
								if node.Type != nil && len(node.Values) == 0 && isQueryRegistry(pkg.Info.TypeOf(node.Type), queryPkg, false) {
									r.ReportAt(node.Pos(), f.Site(node.Pos())+":query.Registry", "%s: unauthorized zero-value query.Registry declaration outside Registry", f.Rel)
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
