// Package architecture holds invariants over package boundaries and single
// owners.
package architecture

import (
	"go/ast"
	"go/types"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

// Family is the architecture invariant table.
var Family = invariants.Family{
	Name: "architecture",
	Invariants: []invariants.Invariant{
		{
			Name:  "package-boundaries",
			Claim: "Graph and query packages cannot import each other or the engine, so adapters stay independent of analysis.",
			Anchors: []invariants.Anchor{
				invariants.Package("internal/graph"),
				invariants.Package("internal/query"),
				invariants.Package("internal/engine"),
			},
			Check: func(r *invariants.Run) {
				check := func(dir, other string) {
					for _, f := range r.GoFiles(invariants.Production, dir) {
						for _, imp := range f.Syntax().Imports {
							path, err := strconv.Unquote(imp.Path.Value)
							r.Must(err)
							for _, forbidden := range []string{"internal/engine", other} {
								if path == r.Go().Pkg(forbidden) {
									r.ReportAt(imp.Pos(), f.Rel+":"+forbidden, "%s must not import %s", dir, forbidden)
								}
							}
						}
					}
				}
				check("internal/graph", "internal/query")
				check("internal/query", "internal/graph")
			},
		},
		{
			Name:  "single-owner-parser-and-yaml-imports",
			Claim: "Only the shared document loader decodes YAML and the graph adapters and parser helpers import Tree-sitter, so decoding stays with its owner.",
			Exempt: []invariants.Exemption{
				{Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4", Reason: "permanent: The shared document loader decodes YAML."},
				{Key: "internal/docload/load.go:yaml:go.yaml.in/yaml/v4/plugin/loaderlimits", Reason: "permanent: The shared document loader limits the cost of decoding YAML."},
				{Key: "internal/graph/adapter_cpp.go:treesitter:github.com/tree-sitter/tree-sitter-cpp/bindings/go", Reason: "permanent: The C++ adapter registers its language grammar."},
				{Key: "internal/graph/adapter_csharp.go:treesitter:github.com/tree-sitter/tree-sitter-c-sharp/bindings/go", Reason: "permanent: The C# adapter registers its language grammar."},
				{Key: "internal/graph/adapter_go.go:treesitter:github.com/tree-sitter/tree-sitter-go/bindings/go", Reason: "permanent: The Go adapter registers its language grammar."},
				{Key: "internal/graph/adapter_java.go:treesitter:github.com/tree-sitter/tree-sitter-java/bindings/go", Reason: "permanent: The Java adapter registers its language grammar."},
				{Key: "internal/graph/adapter_kotlin.go:treesitter:github.com/tree-sitter-grammars/tree-sitter-kotlin/bindings/go", Reason: "permanent: The Kotlin adapter registers its language grammar."},
				{Key: "internal/graph/adapter_php.go:treesitter:github.com/tree-sitter/tree-sitter-php/bindings/go", Reason: "permanent: The PHP adapter registers its language grammar."},
				{Key: "internal/graph/adapter_python.go:treesitter:github.com/tree-sitter/tree-sitter-python/bindings/go", Reason: "permanent: The Python adapter registers its language grammar."},
				{Key: "internal/graph/adapter_ruby.go:treesitter:github.com/tree-sitter/tree-sitter-ruby/bindings/go", Reason: "permanent: The Ruby adapter registers its language grammar."},
				{Key: "internal/graph/adapter_rust.go:treesitter:github.com/tree-sitter/tree-sitter-rust/bindings/go", Reason: "permanent: The Rust adapter registers its language grammar."},
				{Key: "internal/graph/adapter_swift.go:treesitter:github.com/alex-pinkus/tree-sitter-swift/bindings/go", Reason: "permanent: The Swift adapter registers its language grammar."},
				{Key: "internal/graph/adapter_web.go:treesitter:github.com/tree-sitter/tree-sitter-javascript/bindings/go", Reason: "permanent: The JavaScript adapter registers its language grammar."},
				{Key: "internal/graph/adapter_web.go:treesitter:github.com/tree-sitter/tree-sitter-typescript/bindings/go", Reason: "permanent: The TypeScript adapter registers its language grammar."},
				{Key: "internal/graph/parser.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "permanent: The shared parser wraps Tree-sitter nodes and trees."},
				{Key: "internal/graph/settlement/go_settlement.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "permanent: Go settlement resolves syntax nodes for goroutines and channels."},
				{Key: "internal/graph/settlement/go_sync_audit.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "permanent: The Go synchronization check inspects node boundaries."},
				{Key: "internal/graph/settlement/web_promises.go:treesitter:github.com/tree-sitter/go-tree-sitter", Reason: "permanent: Promise settlement follows syntax nodes across web callbacks."},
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
						path := strings.Trim(imp.Path.Value, `"`)
						if isYAMLModule(path) {
							r.ReportAt(imp.Pos(), f.Rel+":yaml:"+path, "%s: competing YAML decoder import %q", f.Rel, path)
						}
						if isTreeSitterModule(path) {
							r.ReportAt(imp.Pos(), f.Rel+":treesitter:"+path, "%s: competing tree-sitter parser import %q", f.Rel, path)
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
