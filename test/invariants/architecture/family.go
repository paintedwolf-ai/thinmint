// Package architecture holds invariants that keep detectors out of Go and
// enforce clean package boundaries.
package architecture

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var allowedCheckFields = map[string]bool{
	"Binding":          true,
	"SameType":         true,
	"Comparison":       true,
	"CallSite":         true,
	"Fatal":            true,
	"Caught":           true,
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
	"LiteralRowHash":  true,
	"HasWrites":       true,
	"RowKind":         true,
	"lost":            true,
	"failed":          true,
	"Framework":       true,
	"ReasonSites":     true,
	"Span":            true,
	"Name":            true,
	"Lang":            true,
	"Container":       true,
	"Skipped":         true,
	"MaySkip":         true,
	"Elsewhere":       true,
	"Assumed":         true,
	"Unknowns":        true,
	"Reasons":         true,
	"Checks":          true,
	"Values":          true,
	"Operations":      true,
	"Loops":           true,
	"Paths":           true,
	"Regions":         true,
	"Exits":           true,
	"Parameters":      true,
	"Cost":            true,
	"checkOrder":      true,
	"compileChecks":   true,
}

var allowedPathFields = map[string]bool{
	"Guard":           true,
	"Assumptions":     true,
	"Merged":          true,
	"MayCatch":        true,
	"SettlementOpen":  true,
	"GuardIncomplete": true,
	"Doubted":         true,
	"TookThen":        true,
	"Checks":          true,
	"Visits":          true,
	"Operations":      true,
	"Regions":         true,
	"Exits":           true,
	"Unknown":         true,
	"Steps":           true,
}

var forbiddenAdapterIdentNames = map[string]bool{
	"Severity":   true,
	"Priority":   true,
	"ClaimClass": true,
	"Advice":     true,
	"Finding":    true,
}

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

// layers lists what each front-end package may import from this module, as
// docs/frontend.md gives it.
var layers = map[string][]string{
	"internal/language":        {"internal/docload"},
	"internal/syntax":          {"internal/docload", "internal/language"},
	"internal/syntax/resolve":  {"internal/syntax", "internal/language"},
	"internal/frameworks":      {"internal/docload", "internal/language", "internal/syntax", "internal/syntax/resolve"},
	"internal/graph":           {},
	"internal/graph/checks":    {"internal/syntax", "internal/syntax/resolve", "internal/frameworks"},
	"internal/graph/lifecycle": {"internal/syntax", "internal/syntax/resolve", "internal/frameworks", "internal/graph/checks"},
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
							r.ReportAt(imp.Pos(), invariants.ID{Call: "package_boundaries", Finding: "forbidden_import", Key: dir + ":" + target}, "%s must not import %s", dir, target)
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
								r.ReportAt(node.Name.Pos(), invariants.ID{Call: "adapter_types", Finding: "forbidden_type", Key: f.Rel + ":type:" + node.Name.Name}, "adapter declares forbidden finding/severity type %s", node.Name.Name)
							}
						case *ast.Field:
							for _, name := range node.Names {
								if forbiddenAdapterIdentNames[name.Name] {
									r.ReportAt(name.Pos(), invariants.ID{Call: "adapter_types", Finding: "forbidden_field", Key: f.Rel + ":field:" + name.Name}, "adapter declares forbidden finding/severity field %s", name.Name)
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
				invariants.Decl("internal/graph", "Test"),
				invariants.Decl("internal/graph", "Path"),
			},
			Check: func(r *invariants.Run) {
				checkStruct := func(structName string, allowed map[string]bool) {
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
									r.ReportAt(field.Pos(), invariants.ID{Call: "model_fields", Finding: "non_model_embedded", Key: structName + "." + name}, "%s embeds non-model field %s", structName, name)
								}
							}
							continue
						}
						for _, name := range field.Names {
							checked++
							if !allowed[name.Name] {
								r.ReportAt(name.Pos(), invariants.ID{Call: "model_fields", Finding: "non_model_field", Key: structName + "." + name.Name}, "%s declares non-model field %s", structName, name.Name)
							}
						}
					}
					r.Expect(checked, "fields on graph."+structName)
				}

				checkStruct("Check", allowedCheckFields)
				checkStruct("Test", allowedTestFields)
				checkStruct("Path", allowedPathFields)
			},
		},
		{
			Name:  "single-owner-parser-and-yaml-imports",
			Claim: "Only the document loader decodes YAML. Only internal/syntax imports the parser and scanner runtime, without the stock grammar bundle.",
			Exempt: []invariants.Exemption{
				{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4", Reason: "permanent: The shared document loader decodes YAML."},
				{Call: "import_ownership", Finding: "competing_yaml", Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4/plugin/loaderlimits", Reason: "permanent: The shared document loader limits the cost of decoding YAML."},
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
						module, _ := strconv.Unquote(imp.Path.Value)
						if isYAMLModule(module) {
							r.ReportAt(imp.Pos(), invariants.ID{Call: "import_ownership", Finding: "competing_yaml", Key: f.Rel + ":yaml:" + module}, "%s: competing YAML decoder import %q", f.Rel, module)
						}
						if forbiddenParserImport(path.Dir(f.Rel), module) {
							r.ReportAt(imp.Pos(), invariants.ID{Call: "import_ownership", Finding: "unexpected_parser", Key: f.Rel + ":treesitter:" + module}, "%s: unexpected parser import %q", f.Rel, module)
						}
					}
				}
				r.Expect(checkedFiles, "production Go files checked for module ownership")
			},
		},
		{
			Name:  "value-fact-writers",
			Claim: "Each fact stored on every graph value has a direct production assignment or keyed initializer.",
			Anchors: []invariants.Anchor{
				invariants.Decl("internal/graph", "Value"),
			},
			Check: checkValueWriters,
		},
		{
			Name:  "single-owner-registry-construction",
			Claim: "Only the engine registry constructor builds the query registry, so every adapter shares one definition of facts.",
			Exempt: []invariants.Exemption{
				{Call: "registry_construction", Finding: "unauthorized_construction", Key: "internal/engine/registry.go:Registry:query.Registry", Reason: "permanent: Registry assembles the engine's shared definitions and facts."},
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
									r.ReportAt(node.Pos(), invariants.ID{Call: "registry_construction", Finding: "unauthorized_construction", Key: f.Site(node.Pos()) + ":query.Registry"}, "%s: unauthorized construction of query.Registry outside Registry", f.Rel)
								}
							case *ast.CallExpr:
								if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "new" {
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

// isQueryRegistryFieldWrite reports whether lhs writes directly to a field of
// query.Registry (or *query.Registry, including through type aliases or
// promoted embedded fields). Assigning a whole Registry value into a named
// result or an enclosing struct field is not a Registry field write.
func isQueryRegistryFieldWrite(pkg *snib.TypedPackage, lhs ast.Expr, queryPkg string) bool {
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

func isYAMLModule(path string) bool {
	return path == "go.yaml.in/yaml/v4" || strings.HasPrefix(path, "go.yaml.in/yaml/v4/") ||
		path == "gopkg.in/yaml.v3" || strings.HasPrefix(path, "gopkg.in/yaml.v3/")
}

func forbiddenParserImport(owner, path string) bool {
	const parser = "github.com/odvcencio/gotreesitter"
	if path == parser || path == parser+"/grammars/runtime" {
		return owner != "internal/syntax"
	}
	return strings.HasPrefix(path, parser+"/") ||
		strings.HasPrefix(path, "github.com/tree-sitter/") ||
		strings.HasPrefix(path, "github.com/tree-sitter-grammars/") ||
		strings.HasPrefix(path, "github.com/alex-pinkus/tree-sitter-swift/") ||
		path == "github.com/smacker/go-tree-sitter" ||
		strings.HasPrefix(path, "github.com/smacker/go-tree-sitter/")
}
