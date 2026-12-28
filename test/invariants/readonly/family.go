// Package readonly holds invariants that keep thinmint analysis read-only.
package readonly

import (
	"go/ast"
	"go/types"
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

// forwardsParameters requires the checked verb and argument slice to be
// forwarded in order. A same-named local is a different object.
func forwardsParameters(info *types.Info, file *ast.File, call *ast.CallExpr) bool {
	if len(call.Args) != 2 || !call.Ellipsis.IsValid() {
		return false
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || call.Pos() < fn.Pos() || call.End() > fn.End() {
			continue
		}
		// Object identity survives assignment. Require the call to be the
		// first operation so neither parameter can change or escape first.
		first, ok := fn.Body.List[0].(*ast.AssignStmt)
		if !ok || len(first.Rhs) != 1 || ast.Unparen(first.Rhs[0]).Pos() != call.Pos() {
			return false
		}
		for _, target := range first.Lhs {
			if _, ok := target.(*ast.Ident); !ok {
				return false
			}
		}
		sig, ok := info.TypeOf(fn.Name).(*types.Signature)
		if !ok || sig.Params().Len() != len(call.Args) {
			return false
		}
		for i, arg := range call.Args {
			id, ok := ast.Unparen(arg).(*ast.Ident)
			if !ok || info.ObjectOf(id) != sig.Params().At(i) {
				return false
			}
		}
		return true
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
			// Keep these keys distinct from the bare site used to report
			// function values and nonconstant arguments inside the helpers.
			Exempt: []invariants.Exemption{
				{Call: "git_door", Finding: "process_exec", Key: "internal/engine/repository.go:gitCommand:process", Reason: "permanent: gitCommand starts Git with a restricted environment and fixed executable."},
				{Call: "git_door", Finding: "forward", Key: "internal/engine/repository.go:git:forward", Reason: "permanent: git forwards both parameters to gitCommand after its callers have supplied a read-only verb."},
			},
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "gitCommand"),
				invariants.Func("internal/engine", "git"),
			},
			Check: func(r *invariants.Run) {
				enginePkg := r.Go().Pkg("internal/engine")
				door := r.FuncDecl("internal/engine", "gitCommand")
				targets := append(
					append([]invariants.Identity(nil), processExecTargets...),
					invariants.Identity{Pkg: enginePkg, Name: "git"},
					invariants.Identity{Pkg: enginePkg, Name: "gitCommand"},
				)

				pkgs := r.TypedPackages(".")
				visited := map[string]bool{}
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						visited[f.Rel] = true
						r.CallsTo(f, pkg.Syntax()[i], snib.ReportUse("call process and Git functions directly"), func(call *ast.CallExpr, id invariants.Identity) {
							site := f.Site(call.Pos())
							if id.Pkg != enginePkg {
								r.ReportAt(call.Pos(), invariants.ID{Call: "git_door", Finding: "process_exec", Key: site + ":process"}, "process execution %s outside the Git door", id)
								// The permission covers starting a process. The executable
								// inside gitCommand is subject to a separate check.
								if call.Pos() < door.Pos() || call.End() > door.End() {
									return
								}
								if id.Pkg != "os/exec" || (id.Name != "Command" && id.Name != "CommandContext") {
									r.ReportAt(call.Pos(), invariants.ID{Call: "git_door", Finding: "wrong_exec_api", Key: site}, "gitCommand must use os/exec.Command, not %s", id)
									return
								}
								index := 0
								if id.Name == "CommandContext" {
									index = 1
								}
								arg := r.Argument(call, index)
								if exe, status := r.StringValue(f, arg, snib.ReportUse("use a constant Git executable")); status == snib.StringConstant && exe != "git" {
									r.ReportAt(arg.Pos(), invariants.ID{Call: "git_door", Finding: "non_git_executable", Key: site}, "gitCommand must execute git, got %q", exe)
								}
								return
							}

							// git forwards the subcommand checked at its callers.
							if r.Exempt(invariants.ID{Call: "git_door", Finding: "forward", Key: site + ":forward"}) {
								if id.Name != "gitCommand" || !forwardsParameters(pkg.Info, pkg.Syntax()[i], call) {
									r.ReportAt(call.Pos(), invariants.ID{Call: "git_door", Finding: "invalid_forward", Key: site}, "forward the checked verb and arguments directly to gitCommand")
								}
								return
							}
							arg := r.Argument(call, 0)
							subcmd, status := r.StringValue(f, arg, snib.ReportUse("use a constant read-only Git verb"))
							if status != snib.StringConstant {
								return
							}
							if !allowedReadOnlyGitSubcommands[subcmd] {
								r.ReportAt(arg.Pos(), invariants.ID{Call: "git_door", Finding: "disallowed_subcommand", Key: site + ":" + subcmd}, "%s subcommand %q is not in the read-only Git allowlist", id.Name, subcmd)
							}
							for _, arg := range call.Args[1:] {
								flag, status := r.StringValue(f, arg, snib.AcceptUse("Git operands include paths and object IDs selected at runtime"))
								if status == snib.StringConstant && (forbiddenGitFlags[flag] || strings.HasPrefix(flag, "--textconv=") || strings.HasPrefix(flag, "--upload-pack=")) {
									r.ReportAt(arg.Pos(), invariants.ID{Call: "git_door", Finding: "forbidden_flag", Key: site + ":" + flag}, "%s passes forbidden Git flag %q", id.Name, flag)
								}
							}
						}, targets...)
					}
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
						if p == "os/exec" {
							r.ReportAt(spec.Pos(), invariants.ID{Call: "git_door", Finding: "tagged_exec_import", Key: f.Rel + ":os/exec"}, "build-tagged production file imports %s outside the Git door", p)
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
						if isNetworkPackage(p) {
							r.ReportAt(spec.Pos(), invariants.ID{Call: "network_imports", Finding: "forbidden_import", Key: f.Rel + ":" + p}, "imports network package %s", p)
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
							r.ReportAt(ref.Pos, invariants.ID{Call: "filesystem_writes", Finding: "forbidden_write", Key: site + ":" + ref.Object.Name}, "filesystem write %s in production code", ref.Object)
						}, forbiddenWriteTargets...)
					}
				}
			},
		},
		{
			Name:  "no-policy-from-scanned-tree",
			Claim: "Only explicit policy entry points load external rules, so scanned files cannot select policy.",
			Exempt: []invariants.Exemption{
				{Call: "policy_loaders", Finding: "forbidden_reference", Key: "internal/query/load.go:LoadModules", Reason: "permanent: The explicit module loader delegates document decoding to docload."},
				{Call: "policy_loaders", Finding: "forbidden_reference", Key: "internal/query/pack.go:Load", Reason: "permanent: Explicit rules paths may name a single module."},
				{Call: "policy_loaders", Finding: "forbidden_reference", Key: "internal/query/pack.go:loadPack", Reason: "permanent: Explicit pack directories require their manifest."},
				{Call: "policy_loaders", Finding: "forbidden_reference", Key: "internal/query/pack.go:packModule", Reason: "permanent: The pack loader reads the modules named in its manifest."},
			},
			Anchors: []invariants.Anchor{
				invariants.Func("internal/query", "Load"),
				invariants.Func("internal/query", "LoadModules"),
				invariants.Func("internal/frameworks", "Load"),
				invariants.Func("internal/frameworks", "Extended"),
				invariants.Func("internal/docload", "Load"),
				invariants.Func("internal/docload", "LoadWithLimits"),
				invariants.Func("internal/docload", "LoadFile"),
			},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages("internal/engine", "internal/graph", "internal/query")
				targets := []invariants.Identity{
					{Pkg: r.Go().Pkg("internal/query"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/query"), Name: "LoadModules"},
					{Pkg: r.Go().Pkg("internal/frameworks"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/frameworks"), Name: "Extended"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "LoadWithLimits"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "LoadFile"},
				}
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						r.RefsTo(f, pkg.Syntax()[i], func(ref invariants.Reference) {
							site := f.Site(ref.Pos)
							r.ReportAt(ref.Pos, invariants.ID{Call: "policy_loaders", Finding: "forbidden_reference", Key: site}, "external policy loader %s referenced inside analysis packages", ref.Object)
						}, targets...)
					}
				}
			},
		},
	},
}
