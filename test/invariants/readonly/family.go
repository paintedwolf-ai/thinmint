// Package readonly holds invariants that keep thinmint analysis read-only.
package readonly

import (
	"go/ast"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/snib"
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

var processExecTargets = []invariants.Identity{
	{Pkg: "os/exec", Name: "Command"},
	{Pkg: "os/exec", Name: "CommandContext"},
	{Pkg: "syscall", Name: "Exec"},
	{Pkg: "syscall", Name: "ForkExec"},
	{Pkg: "syscall", Name: "StartProcess"},
	{Pkg: "os", Name: "StartProcess"},
}

// forbiddenWriteTargets lists the write functions and methods of os (and
// io/ioutil) with these names as of Go 1.26; review when the Go version moves.
var forbiddenWriteTargets = []invariants.Identity{
	{Pkg: "os", Name: "WriteFile"},
	{Pkg: "os", Name: "Create"},
	{Pkg: "os", Name: "CreateTemp"},
	{Pkg: "os", Name: "OpenFile"},
	{Pkg: "os", Name: "Remove"},
	{Pkg: "os", Name: "RemoveAll"},
	{Pkg: "os", Name: "Rename"},
	{Pkg: "os", Name: "Mkdir"},
	{Pkg: "os", Name: "MkdirAll"},
	{Pkg: "os", Name: "MkdirTemp"},
	{Pkg: "os", Name: "Symlink"},
	{Pkg: "os", Name: "Link"},
	{Pkg: "os", Name: "Chmod"},
	{Pkg: "os", Name: "Chown"},
	{Pkg: "os", Name: "Truncate"},
	{Pkg: "os", Recv: "File", Name: "Chmod"},
	{Pkg: "os", Recv: "File", Name: "Chown"},
	{Pkg: "os", Recv: "File", Name: "Truncate"},
	{Pkg: "os", Recv: "Root", Name: "WriteFile"},
	{Pkg: "os", Recv: "Root", Name: "Create"},
	{Pkg: "os", Recv: "Root", Name: "OpenFile"},
	{Pkg: "os", Recv: "Root", Name: "Remove"},
	{Pkg: "os", Recv: "Root", Name: "RemoveAll"},
	{Pkg: "os", Recv: "Root", Name: "Rename"},
	{Pkg: "os", Recv: "Root", Name: "Mkdir"},
	{Pkg: "os", Recv: "Root", Name: "MkdirAll"},
	{Pkg: "os", Recv: "Root", Name: "Symlink"},
	{Pkg: "os", Recv: "Root", Name: "Link"},
	{Pkg: "os", Recv: "Root", Name: "Chmod"},
	{Pkg: "os", Recv: "Root", Name: "Chown"},
	{Pkg: "io/ioutil", Name: "WriteFile"},
	{Pkg: "io/ioutil", Name: "TempFile"},
	{Pkg: "io/ioutil", Name: "TempDir"},
}

var allowedReadOnlyGitSubcommands = map[string]bool{
	"rev-parse": true,
	"ls-files":  true,
	"ls-tree":   true,
	"cat-file":  true,
}

var forbiddenGitFlags = map[string]bool{
	"--textconv":    true,
	"--filters":     true,
	"--ext-diff":    true,
	"--upload-pack": true,
	"-c":            true,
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
				enginePkg := r.Go().Pkg("internal/engine")
				targets := append(
					append([]invariants.Identity(nil), processExecTargets...),
					invariants.Identity{Pkg: enginePkg, Name: "git"},
					invariants.Identity{Pkg: enginePkg, Name: "gitCommand"},
				)

				pkgs := r.TypedPackages(".")
				visited := map[string]bool{}
				foundGitCommand := false
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						visited[f.Rel] = true
						if f.Rel == "internal/engine/repository.go" {
							for _, decl := range pkg.Syntax()[i].Decls {
								if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "gitCommand" {
									foundGitCommand = true
								}
							}
						}
						r.CallsTo(f, pkg.Syntax()[i], snib.ReportUse("call process and Git functions directly"), func(call *ast.CallExpr, id invariants.Identity) {
							site := f.Site(call.Pos())
							if id.Pkg != enginePkg {
								if site != "internal/engine/repository.go:gitCommand" {
									r.ReportKey(site, call.Pos(), "process execution %s outside the Git door", id)
									return
								}
								if id.Pkg != "os/exec" || (id.Name != "Command" && id.Name != "CommandContext") {
									r.ReportKey(site, call.Pos(), "gitCommand must use os/exec.Command, not %s", id)
									return
								}
								index := 0
								if id.Name == "CommandContext" {
									index = 1
								}
								arg := r.Argument(call, index)
								if exe, status := r.StringValue(f, arg, snib.ReportUse("use a constant Git executable")); status == snib.StringConstant && exe != "git" {
									r.ReportKey(site, arg.Pos(), "gitCommand must execute git, got %q", exe)
								}
								return
							}

							// git forwards the subcommand checked at its callers.
							if site == "internal/engine/repository.go:git" {
								return
							}
							arg := r.Argument(call, 0)
							subcmd, status := r.StringValue(f, arg, snib.ReportUse("use a constant read-only Git verb"))
							if status != snib.StringConstant {
								return
							}
							if !allowedReadOnlyGitSubcommands[subcmd] {
								r.ReportKey(site+":"+subcmd, arg.Pos(), "%s subcommand %q is not in the read-only Git allowlist", id.Name, subcmd)
							}
							for _, arg := range call.Args[1:] {
								flag, status := r.StringValue(f, arg, snib.AcceptUse("Git operands include paths and object IDs selected at runtime"))
								if status == snib.StringConstant && (forbiddenGitFlags[flag] || strings.HasPrefix(flag, "--textconv=") || strings.HasPrefix(flag, "--upload-pack=")) {
									r.ReportKey(site+":"+flag, arg.Pos(), "%s passes forbidden Git flag %q", id.Name, flag)
								}
							}
						}, targets...)
					}
				}
				if !foundGitCommand {
					r.Report("internal/engine/repository.go:gitCommand not found")
				}
				// Also inspect build-tagged production files excluded from the current host's build tags.
				for _, f := range r.GoFiles(invariants.Production, ".") {
					if visited[f.Rel] || strings.HasPrefix(f.Rel, "test/") {
						continue
					}
					for _, spec := range f.Syntax().Imports {
						p, err := strconv.Unquote(spec.Path.Value)
						if err != nil {
							continue
						}
						if p == "os/exec" && !r.Exempt(f.Rel+":os/exec") {
							r.ReportAt(spec.Pos(), "build-tagged production file imports %s outside the Git door", p)
						}
					}
				}
			},
		},
		{
			Name:    "no-network-imports",
			Anchors: []invariants.Anchor{invariants.Package("internal/engine")},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, ".") {
					for _, spec := range f.Syntax().Imports {
						p, err := strconv.Unquote(spec.Path.Value)
						if err != nil {
							continue
						}
						if isNetworkPackage(p) && !r.Exempt(f.Rel+":"+p) {
							r.ReportAt(spec.Pos(), "imports network package %s", p)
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
						r.RefsTo(f, pkg.Syntax()[i], func(ref invariants.Reference) {
							site := f.Site(ref.Pos)
							if !r.Exempt(site + ":" + ref.Object.Name) {
								r.ReportAt(ref.Pos, "filesystem write %s in production code", ref.Object)
							}
						}, forbiddenWriteTargets...)
					}
				}
			},
		},
		{
			Name: "no-policy-from-scanned-tree",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/query", "Load"),
				invariants.Func("internal/graph/frameworks", "Load"),
				invariants.Func("internal/docload", "Load"),
				invariants.Func("internal/docload", "LoadWithLimits"),
			},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages("internal/engine", "internal/graph", "internal/query")
				targets := []invariants.Identity{
					{Pkg: r.Go().Pkg("internal/query"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/graph/frameworks"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "LoadWithLimits"},
				}
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						r.RefsTo(f, pkg.Syntax()[i], func(ref invariants.Reference) {
							site := f.Site(ref.Pos)
							// Explicit CLI policy doors delegate YAML/JSON reading to docload.Load.
							if site == "internal/graph/frameworks/frameworks.go:Load" ||
								site == "internal/query/load.go:Load" {
								return
							}
							if !r.Exempt(site) {
								r.ReportAt(ref.Pos, "external policy loader %s referenced inside analysis packages", ref.Object)
							}
						}, targets...)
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
