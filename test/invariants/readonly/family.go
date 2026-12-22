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
			Name:  "processes-go-through-the-git-door",
			Claim: "Only the Git entry point starts processes and callers use read-only commands, so analysis cannot run arbitrary programs.",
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
						r.RefsTo(f, pkg.Syntax()[i], func(ref invariants.Reference) {
							pkgPath := ref.Object.Pkg
							name := ref.Object.Name
							site := f.Site(ref.Pos)

							// 1. os/exec.Command*, syscall.Exec/ForkExec/StartProcess, and os.StartProcess only inside internal/engine/repository.go:gitCommand,
							// and gitCommand must invoke the literal "git" executable directly.
							if pkgPath != enginePkg {
								if site != "internal/engine/repository.go:gitCommand" {
									if !r.Exempt(site) {
										r.ReportAt(ref.Pos, site+":process", "process execution %s.%s outside the Git door", pkgPath, name)
									}
									return
								}
								if ref.Use != snib.RefCall {
									r.ReportAt(ref.Pos, site, "gitCommand must call os/exec.Command directly, not reference %s.%s as a value", pkgPath, name)
									return
								}
								if pkgPath != "os/exec" || (name != "Command" && name != "CommandContext") {
									r.ReportAt(ref.Pos, site, "gitCommand must use os/exec.Command, not %s.%s", pkgPath, name)
									return
								}
								call := ref.Node.(*ast.CallExpr)
								binIdx := 0
								if name == "CommandContext" {
									binIdx = 1
								}
								if len(call.Args) <= binIdx {
									r.ReportAt(ref.Pos, site, "gitCommand invokes %s.%s without executable", pkgPath, name)
								} else if exe, status := r.StringValue(f, call.Args[binIdx], snib.AcceptUse("the rule reports a dynamic executable below")); status != snib.StringConstant || exe != "git" {
									r.ReportAt(ref.Pos, site, "gitCommand executable must be literal \"git\", got %q", exe)
								}
								return
							}

							// 2. Every use of git(...) or gitCommand(...) must pass a literal read-only subcommand
							// and must not pass config/filter/textconv escape flags.
							if site == "internal/engine/repository.go:git" {
								return
							}
							if ref.Use != snib.RefCall {
								if !r.Exempt(site) {
									r.ReportAt(ref.Pos, site, "%s referenced as a value without a constant read-only Git verb", name)
								}
								return
							}
							call := ref.Node.(*ast.CallExpr)
							if len(call.Args) == 0 {
								r.ReportAt(ref.Pos, site, "%s called with no subcommand", name)
								return
							}
							subcmd, status := r.StringValue(f, call.Args[0], snib.AcceptUse("the rule reports a dynamic verb below"))
							if status != snib.StringConstant {
								r.ReportAt(ref.Pos, site, "%s subcommand must be a constant read-only Git verb", name)
								return
							}
							if !allowedReadOnlyGitSubcommands[subcmd] && !r.Exempt(site+":"+subcmd) {
								r.ReportAt(ref.Pos, site+":"+subcmd, "%s subcommand %q is not in the read-only Git allowlist", name, subcmd)
							}
							for _, arg := range call.Args[1:] {
								if flag, status := r.StringValue(f, arg, snib.AcceptUse("only literal option names are checked")); status == snib.StringConstant {
									if forbiddenGitFlags[flag] || strings.HasPrefix(flag, "--textconv=") || strings.HasPrefix(flag, "--upload-pack=") {
										r.ReportAt(arg.Pos(), site, "%s passes forbidden Git flag %q", name, flag)
									}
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
							r.ReportAt(spec.Pos(), f.Rel+":"+p, "build-tagged production file imports %s outside the Git door", p)
						}
					}
				}
			},
		},
		{
			Name:    "no-network-imports",
			Claim:   "Production files cannot import network clients, so analysis stays local.",
			Anchors: []invariants.Anchor{invariants.Package("internal/engine")},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, ".") {
					for _, spec := range f.Syntax().Imports {
						p, err := strconv.Unquote(spec.Path.Value)
						if err != nil {
							continue
						}
						if isNetworkPackage(p) && !r.Exempt(f.Rel+":"+p) {
							r.ReportAt(spec.Pos(), f.Rel+":"+p, "imports network package %s", p)
						}
					}
				}
			},
		},
		{
			Name:    "no-filesystem-writes",
			Claim:   "Production code cannot call filesystem mutation APIs, so analysis leaves the scanned tree intact.",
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
								r.ReportAt(ref.Pos, site+":"+ref.Object.Name, "filesystem write %s in production code", ref.Object)
							}
						}, forbiddenWriteTargets...)
					}
				}
			},
		},
		{
			Name:  "no-policy-from-scanned-tree",
			Claim: "Only explicit policy entry points load external rules, so scanned files cannot select policy.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/query", "Load"),
				invariants.Func("internal/query", "LoadModules"),
				invariants.Func("internal/graph/frameworks", "Load"),
				invariants.Func("internal/docload", "Load"),
				invariants.Func("internal/docload", "LoadWithLimits"),
			},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages("internal/engine", "internal/graph", "internal/query")
				targets := []invariants.Identity{
					{Pkg: r.Go().Pkg("internal/query"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/query"), Name: "LoadModules"},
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
							// Explicit CLI policy doors delegate YAML/JSON reading to docload.
							switch site {
							case "internal/graph/frameworks/frameworks.go:Load",
								"internal/query/load.go:LoadModules",
								"internal/query/pack.go:Load",
								"internal/query/pack.go:loadPack",
								"internal/query/pack.go:packModule":
								return
							}
							if !r.Exempt(site) {
								r.ReportAt(ref.Pos, site, "external policy loader %s referenced inside analysis packages", ref.Object)
							}
						}, targets...)
					}
				}
			},
		},
		{
			Name:    "no-model-clients",
			Claim:   "Production packages cannot import model clients, so analysis remains local and deterministic.",
			Anchors: []invariants.Anchor{invariants.Package("internal/engine")},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, ".") {
					for _, spec := range f.Syntax().Imports {
						p, err := strconv.Unquote(spec.Path.Value)
						if err != nil {
							continue
						}
						if isModelPackage(p) && !r.Exempt(f.Rel+":"+p) {
							r.ReportAt(spec.Pos(), f.Rel+":"+p, "imports model client package %s", p)
						}
					}
				}
			},
		},
	},
}
