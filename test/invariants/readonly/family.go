// Package readonly holds invariants that keep thinmint analysis read-only.
package readonly

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/arch"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var productionScope = arch.Packages("./...").Except("test/...")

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

// forbiddenCmdMutatedFields are the os/exec.Cmd fields whose mutation outside
// gitCommand would bypass the fixed executable, hardened Git flags, restricted
// environment, or working directory even when the *exec.Cmd came from gitCommand.
// I/O plumbing fields (Stderr, Stdout, Stdin) remain legal for callers such as
// listingLimits.output.
var forbiddenCmdMutatedFields = map[string]bool{
	"Path": true,
	"Args": true,
	"Env":  true,
	"Dir":  true,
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
	{Pkg: "os", Name: "Lchown"},
	{Pkg: "os", Name: "Chtimes"},
	{Pkg: "os", Name: "CopyFS"},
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
	{Pkg: "os", Recv: "Root", Name: "Lchown"},
	{Pkg: "os", Recv: "Root", Name: "Chtimes"},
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

func isExecCmdType(t types.Type, allowPointer bool) bool {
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
	return named.Obj().Pkg().Path() == "os/exec" && named.Obj().Name() == "Cmd"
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

// checkDirectCmdConstructionAndMutation rejects direct os/exec.Cmd construction
// (composite literals, new(exec.Cmd), zero-value var declarations, including
// through type aliases) everywhere in production code, and rejects assignments
// to Cmd.{Path,Args,Env,Dir} outside gitCommand.
//
// Note: arch.ConstructionBoundary requires at least one active owner and flags
// unused owners as stale_exemption; because gitCommand constructs *exec.Cmd via
// exec.Command("git", ...) rather than a direct Cmd literal, direct construction
// is forbidden everywhere while arch.ExclusiveOwner enforces processExecTargets
// ownership and build-context / unexamined-file coverage.
func checkDirectCmdConstructionAndMutation(r *invariants.Run, tp *snib.TypedPackage, f *snib.GoFile, syn *ast.File, door *ast.FuncDecl, seen map[string]bool) {
	inDoor := func(pos token.Pos) bool {
		return door != nil && pos >= door.Pos() && pos <= door.End()
	}
	reportOnce := func(pos token.Pos, id invariants.ID, format string, args ...any) {
		p := r.Go().Fset.Position(pos)
		k := f.Rel + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Column) + ":" + id.Call + ":" + id.Finding + ":" + id.Key
		if seen[k] {
			return
		}
		seen[k] = true
		r.ReportAt(pos, id, format, args...)
	}

	ast.Inspect(syn, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.CompositeLit:
			if isExecCmdType(tp.Info.TypeOf(node), false) || (node.Type == nil && isExecCmdType(tp.Info.TypeOf(node), true)) {
				site := f.Site(node.Pos())
				reportOnce(node.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: site + ":os/exec.Cmd"}, "direct construction of os/exec.Cmd outside exec.Command")
			}
		case *ast.CallExpr:
			if id, ok := ast.Unparen(node.Fun).(*ast.Ident); ok && len(node.Args) == 1 {
				if b, ok := tp.Info.Uses[id].(*types.Builtin); ok && b.Name() == "new" {
					if tv := tp.Info.Types[node.Args[0]]; tv.IsType() && isExecCmdType(tv.Type, false) {
						site := f.Site(node.Pos())
						reportOnce(node.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: site + ":os/exec.Cmd"}, "direct new(os/exec.Cmd) outside exec.Command")
					}
				}
			}
		case *ast.GenDecl:
			if node.Tok != token.VAR {
				return true
			}
			for _, spec := range node.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Values) > 0 {
					continue
				}
				for _, name := range vs.Names {
					obj := tp.Info.Defs[name]
					if obj != nil && isExecCmdType(obj.Type(), false) {
						site := f.Site(name.Pos())
						reportOnce(name.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "construction", Key: site + ":os/exec.Cmd"}, "direct zero-value os/exec.Cmd declaration outside exec.Command")
					}
				}
			}
		case *ast.AssignStmt:
			if inDoor(node.Pos()) {
				return true
			}
			for _, lhs := range node.Lhs {
				sel, ok := ast.Unparen(lhs).(*ast.SelectorExpr)
				if !ok || !forbiddenCmdMutatedFields[sel.Sel.Name] {
					continue
				}
				if isExecCmdType(tp.Info.TypeOf(sel.X), true) {
					site := f.Site(sel.Pos())
					reportOnce(sel.Pos(), invariants.ID{Call: "cmd_boundary", Finding: "cmd_mutation", Key: site + ":Cmd." + sel.Sel.Name}, "mutating os/exec.Cmd.%s outside gitCommand", sel.Sel.Name)
				}
			}
		}
		return true
	})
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
				{Call: "git_door", Finding: "forward", Key: "internal/engine/repository.go:git:forward", Reason: "permanent: git forwards both parameters to gitCommand after its callers have supplied a read-only verb."},
			},
			Anchors: []invariants.Anchor{
				invariants.Func("internal/engine", "gitCommand"),
				invariants.Func("internal/engine", "git"),
			},
			Check: func(r *invariants.Run) {
				enginePkg := r.Go().Pkg("internal/engine")
				door := r.FuncDecl("internal/engine", "gitCommand")

				// Enforce process-execution ownership across all Layout.Contexts
				// and fail closed on any unexamined production file.
				arch.ExclusiveOwner(r, "git_door_exec", productionScope, processExecTargets,
					arch.Func(invariants.Identity{Pkg: enginePkg, Name: "gitCommand"}, "permanent: gitCommand starts Git with a restricted environment and fixed executable."),
				)

				targets := append(
					append([]invariants.Identity(nil), processExecTargets...),
					invariants.Identity{Pkg: enginePkg, Name: "git"},
					invariants.Identity{Pkg: enginePkg, Name: "gitCommand"},
				)

				targetSet := make(map[invariants.Identity]bool, len(targets))
				for _, t := range targets {
					targetSet[t] = true
				}
				constStringInPkg := func(tp *snib.TypedPackage, expr ast.Expr) (string, bool) {
					tv, ok := tp.Info.Types[expr]
					if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
						return "", false
					}
					return constant.StringVal(tv.Value), true
				}

				seenFiles := map[string]bool{}
				seenCmdFindings := map[string]bool{}
				for _, prog := range r.Corpus.Programs() {
					for _, pkgPath := range prog.Order {
						pkg := prog.Packages[pkgPath]
						for i, f := range pkg.Files {
							if f.IsTest || strings.HasPrefix(f.Rel, "test/") {
								continue
							}
							syn := pkg.Syntax()[i]
							checkDirectCmdConstructionAndMutation(r, pkg, f, syn, door, seenCmdFindings)

							// Skip duplicate evaluation of the same file across contexts.
							if seenFiles[f.Rel] {
								continue
							}
							seenFiles[f.Rel] = true
							r.RefsInPackage(pkg, f, syn, func(ref invariants.Reference) {
								if !targetSet[ref.Object] {
									return
								}
								id := ref.Object
								site := f.Site(ref.Pos)
								if ref.Use != snib.RefCall {
									// Outside-door processExecTargets value uses are already
									// reported by arch.ExclusiveOwner; still report value uses
									// of git/gitCommand everywhere and of processExecTargets
									// inside gitCommand.
									if id.Pkg != enginePkg && (ref.Pos < door.Pos() || ref.Pos > door.End()) {
										return
									}
									r.ReportAt(ref.Pos, invariants.ID{Call: "calls_to", Finding: "value_use", Key: site}, "call process and Git functions directly")
									return
								}
								call := ref.Node.(*ast.CallExpr)
								if id.Pkg != enginePkg {
									// Outside-door references are already reported by
									// arch.ExclusiveOwner; inside gitCommand verify the
									// exact API and constant "git" executable.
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
									exe, ok := constStringInPkg(pkg, arg)
									if !ok {
										r.ReportAt(arg.Pos(), invariants.ID{Call: "string_value", Finding: "not_constant", Key: site}, "use a constant Git executable")
										return
									}
									if exe != "git" {
										r.ReportAt(arg.Pos(), invariants.ID{Call: "git_door", Finding: "non_git_executable", Key: site}, "gitCommand must execute git, got %q", exe)
									}
									return
								}

								// git forwards the subcommand checked at its callers.
								if r.Exempt(invariants.ID{Call: "git_door", Finding: "forward", Key: site + ":forward"}) {
									if id.Name != "gitCommand" || !forwardsParameters(pkg.Info, syn, call) {
										r.ReportAt(call.Pos(), invariants.ID{Call: "git_door", Finding: "invalid_forward", Key: site}, "forward the checked verb and arguments directly to gitCommand")
									}
									return
								}
								arg := r.Argument(call, 0)
								subcmd, ok := constStringInPkg(pkg, arg)
								if !ok {
									r.ReportAt(arg.Pos(), invariants.ID{Call: "string_value", Finding: "not_constant", Key: site}, "use a constant read-only Git verb")
									return
								}
								if !allowedReadOnlyGitSubcommands[subcmd] {
									r.ReportAt(arg.Pos(), invariants.ID{Call: "git_door", Finding: "disallowed_subcommand", Key: site + ":" + subcmd}, "%s subcommand %q is not in the read-only Git allowlist", id.Name, subcmd)
								}
								for _, arg := range call.Args[1:] {
									if flag, ok := constStringInPkg(pkg, arg); ok && (forbiddenGitFlags[flag] || strings.HasPrefix(flag, "--textconv=") || strings.HasPrefix(flag, "--upload-pack=")) {
										r.ReportAt(arg.Pos(), invariants.ID{Call: "git_door", Finding: "forbidden_flag", Key: site + ":" + flag}, "%s passes forbidden Git flag %q", id.Name, flag)
									}
								}
							})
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
				arch.ForbidReferences(r, "filesystem_writes", productionScope, forbiddenWriteTargets...)
			},
		},
		{
			Name:  "no-policy-from-scanned-tree",
			Claim: "Only explicit policy entry points load external rules, so scanned files cannot select policy.",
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
				queryPkg := r.Go().Pkg("internal/query")
				policyScope := arch.Packages(
					"internal/engine/...",
					"internal/graph/...",
					"internal/index/...",
					"internal/query/...",
				)
				targets := []invariants.Identity{
					{Pkg: queryPkg, Name: "Load"},
					{Pkg: queryPkg, Name: "LoadModules"},
					{Pkg: r.Go().Pkg("internal/frameworks"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/frameworks"), Name: "Extended"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "Load"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "LoadWithLimits"},
					{Pkg: r.Go().Pkg("internal/docload"), Name: "LoadFile"},
				}
				arch.ExclusiveOwner(r, "policy_loaders", policyScope, targets,
					arch.Func(invariants.Identity{Pkg: queryPkg, Name: "LoadModules"}, "permanent: The explicit module loader delegates document decoding to docload."),
					arch.Func(invariants.Identity{Pkg: queryPkg, Name: "Load"}, "permanent: Explicit rules paths may name a single module."),
					arch.Func(invariants.Identity{Pkg: queryPkg, Name: "loadPack"}, "permanent: Explicit pack directories require their manifest."),
					arch.Func(invariants.Identity{Pkg: queryPkg, Name: "packModule"}, "permanent: The pack loader reads the modules named in its manifest."),
				)
			},
		},
	},
}
