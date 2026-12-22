// Package readonly holds invariants that keep thinmint analysis read-only.
package readonly

import (
	"go/ast"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var forbiddenNetworkPackages = []string{
	"net",
	"net/http",
	"net/rpc",
	"net/smtp",
	"net/textproto",
	"crypto/tls",
}

var forbiddenModelImportPrefixes = []string{
	"github.com/openai/",
	"github.com/sashabaranov/go-openai",
	"github.com/anthropics/",
	"google.golang.org/genai",
	"cloud.google.com/go/vertexai",
	"cloud.google.com/go/aiplatform",
	"github.com/ollama/",
	"github.com/aws/aws-sdk-go",
}

var forbiddenWriteFuncs = map[string]bool{
	"WriteFile":  true,
	"Create":     true,
	"CreateTemp": true,
	"OpenFile":   true,
	"Remove":     true,
	"RemoveAll":  true,
	"Rename":     true,
	"Mkdir":      true,
	"MkdirAll":   true,
	"MkdirTemp":  true,
	"Symlink":    true,
	"Link":       true,
	"Chmod":      true,
	"Chown":      true,
	"Truncate":   true,
}

var allowedReadOnlyGitSubcommands = map[string]bool{
	"rev-parse": true,
	"ls-files":  true,
	"ls-tree":   true,
	"cat-file":  true,
}

func isNetworkPackage(p string) bool {
	if p == "net" {
		return true
	}
	for _, known := range forbiddenNetworkPackages[1:] {
		if p == known || strings.HasPrefix(p, known+"/") {
			return true
		}
	}
	return false
}

func isModelPackage(p string) bool {
	for _, prefix := range forbiddenModelImportPrefixes {
		if p == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// Family is the read-only invariant table.
var Family = invariants.Family{
	Name: "read-only",
	Invariants: []invariants.Invariant{
		{
			Name: "processes-go-through-the-git-door",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "gitCommand"),
				invariants.Func("internal/engine", "git"),
			},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages(".")
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						ast.Inspect(pkg.Syntax()[i], func(n ast.Node) bool {
							call, ok := n.(*ast.CallExpr)
							if !ok {
								return true
							}
							res := pkg.Callee(call)
							if res.IsUnresolved() {
								r.ReportAt(res.Pos, "unresolved call: %s", res.Reason)
								return true
							}
							if !res.IsResolved() || res.Object.Pkg == "" {
								return true
							}
							pkgPath := res.Object.Pkg
							name := res.Object.Name
							site := f.Site(call.Pos())

							// 1. os/exec.Command* and syscall.Exec/ForkExec only inside internal/engine/repository.go:gitCommand.
							if (pkgPath == "os/exec" && (name == "Command" || name == "CommandContext")) ||
								(pkgPath == "syscall" && (name == "Exec" || name == "ForkExec" || name == "StartProcess")) ||
								(pkgPath == "os" && name == "StartProcess") {
								if site != "internal/engine/repository.go:gitCommand" && !r.Exempt(site) {
									r.ReportAt(call.Pos(), "process execution %s.%s outside the Git door", pkgPath, name)
								}
							}

							// 2. Every call to git(...) or gitCommand(...) must pass a literal read-only subcommand.
							if pkgPath == r.Go().Pkg("internal/engine") && (name == "git" || name == "gitCommand") {
								if site == "internal/engine/repository.go:git" {
									return true
								}
								if len(call.Args) == 0 {
									r.ReportAt(call.Pos(), "%s called with no subcommand", name)
									return true
								}
								subcmd, ok := r.Go().ConstString(f, call.Args[0])
								if !ok {
									r.ReportAt(call.Pos(), "%s subcommand must be a constant read-only Git verb", name)
									return true
								}
								if !allowedReadOnlyGitSubcommands[subcmd] && !r.Exempt(site+":"+subcmd) {
									r.ReportAt(call.Pos(), "%s subcommand %q is not in the read-only Git allowlist", name, subcmd)
								}
							}
							return true
						})
					}
				}
			},
		},
		{
			Name:    "no-network-imports",
			Anchors: []invariants.Anchor{invariants.Package("internal/engine")},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages(".")
				for _, pkg := range pkgs {
					for _, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						for _, imp := range pkg.Types.Imports() {
							p := imp.Path()
							if isNetworkPackage(p) && f.Imports(p) && !r.Exempt(f.Rel+":"+p) {
								r.Report("%s: imports network package %s", f.Rel, p)
							}
						}
					}
				}
			},
		},
		{
			Name:    "no-filesystem-writes",
			Anchors: []invariants.Anchor{invariants.Package("internal/engine")},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages(".")
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						ast.Inspect(pkg.Syntax()[i], func(n ast.Node) bool {
							call, ok := n.(*ast.CallExpr)
							if !ok {
								return true
							}
							res := pkg.Callee(call)
							if res.IsUnresolved() {
								r.ReportAt(res.Pos, "unresolved call: %s", res.Reason)
								return true
							}
							if !res.IsResolved() || res.Object.Pkg == "" {
								return true
							}
							pkgPath := res.Object.Pkg
							name := res.Object.Name
							if (pkgPath == "os" && forbiddenWriteFuncs[name]) ||
								(pkgPath == "io/ioutil" && (name == "WriteFile" || name == "TempFile" || name == "TempDir")) {
								site := f.Site(call.Pos())
								if !r.Exempt(site + ":" + name) {
									r.ReportAt(call.Pos(), "filesystem write %s.%s in production code", pkgPath, name)
								}
							}
							return true
						})
					}
				}
			},
		},
		{
			Name: "no-policy-from-scanned-tree",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/query", "Load"),
				invariants.Func("internal/graph/frameworks", "Load"),
			},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages("internal/engine", "internal/graph", "internal/query")
				queryPkg := r.Go().Pkg("internal/query")
				fwPkg := r.Go().Pkg("internal/graph/frameworks")
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						ast.Inspect(pkg.Syntax()[i], func(n ast.Node) bool {
							call, ok := n.(*ast.CallExpr)
							if !ok {
								return true
							}
							res := pkg.Callee(call)
							if res.IsUnresolved() {
								r.ReportAt(res.Pos, "unresolved call: %s", res.Reason)
								return true
							}
							if !res.IsResolved() || res.Object.Pkg == "" {
								return true
							}
							pkgPath := res.Object.Pkg
							name := res.Object.Name
							if (pkgPath == queryPkg && name == "Load") || (pkgPath == fwPkg && name == "Load") {
								site := f.Site(call.Pos())
								// frameworks.Load is itself the --frameworks-file door delegating YAML/JSON reading to query.Load.
								if site == "internal/graph/frameworks/frameworks.go:Load" {
									return true
								}
								if !r.Exempt(site) {
									r.ReportAt(call.Pos(), "external policy loader %s.%s called inside analysis packages", pkgPath, name)
								}
							}
							return true
						})
					}
				}
			},
		},
		{
			Name:    "no-model-clients",
			Anchors: []invariants.Anchor{invariants.Package("internal/engine")},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, ".") {
					for _, spec := range f.Syntax().Imports {
						p, err := strconv.Unquote(spec.Path.Value)
						if err != nil {
							continue
						}
						if isModelPackage(p) && !r.Exempt(f.Rel+":"+p) {
							r.ReportAt(spec.Pos(), "imports model client package %s", p)
						}
					}
				}
			},
		},
	},
}
