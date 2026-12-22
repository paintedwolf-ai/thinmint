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

var forbiddenGitFlags = map[string]bool{
	"--textconv":    true,
	"--filters":     true,
	"--ext-diff":    true,
	"--upload-pack": true,
	"-c":            true,
}

var requiredGitHardeningFlags = []string{
	"--no-pager",
	"--no-replace-objects",
}

var requiredGitHardeningConfigs = []string{
	"core.fsmonitor=false",
	"core.hooksPath=/dev/null",
}

var requiredGitHardeningEnv = []string{
	"GIT_ALLOW_PROTOCOL=",
	"GIT_NO_LAZY_FETCH=1",
	"GIT_OPTIONAL_LOCKS=0",
}

func collectSliceStrings(e ast.Expr, locals map[string][]string) []string {
	switch x := e.(type) {
	case *ast.BasicLit:
		if v, err := strconv.Unquote(x.Value); err == nil {
			return []string{v}
		}
	case *ast.Ident:
		if vals, ok := locals[x.Name]; ok {
			return append([]string(nil), vals...)
		}
	case *ast.CompositeLit:
		var out []string
		for _, elt := range x.Elts {
			out = append(out, collectSliceStrings(elt, locals)...)
		}
		return out
	case *ast.CallExpr:
		if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "append" {
			var out []string
			for _, arg := range x.Args {
				out = append(out, collectSliceStrings(arg, locals)...)
			}
			return out
		}
	}
	return nil
}

func containsPair(items []string, a, b string) bool {
	for i := 0; i+1 < len(items); i++ {
		if items[i] == a && items[i+1] == b {
			return true
		}
	}
	return false
}

func inspectGitCommandHardening(r *invariants.Run, fn *ast.FuncDecl) {
	if fn.Body == nil {
		r.ReportAt(fn.Pos(), "gitCommand has no body")
		return
	}
	locals := map[string][]string{}
	var cmdVar string
	var cmdArgs []string
	var envVals []string

	for _, stmt := range fn.Body.List {
		asgn, ok := stmt.(*ast.AssignStmt)
		if !ok || len(asgn.Lhs) != 1 || len(asgn.Rhs) != 1 {
			continue
		}
		// Track local string-slice bindings (e.g. full := append([]string{...}, args...)).
		if id, ok := asgn.Lhs[0].(*ast.Ident); ok {
			if call, isCall := asgn.Rhs[0].(*ast.CallExpr); isCall {
				if sel, isSel := call.Fun.(*ast.SelectorExpr); isSel && (sel.Sel.Name == "Command" || sel.Sel.Name == "CommandContext") {
					cmdVar = id.Name
					argStart := 1
					if sel.Sel.Name == "CommandContext" {
						argStart = 2
					}
					for _, arg := range call.Args[min(argStart, len(call.Args)):] {
						cmdArgs = append(cmdArgs, collectSliceStrings(arg, locals)...)
					}
					continue
				}
			}
			if vals := collectSliceStrings(asgn.Rhs[0], locals); len(vals) > 0 {
				locals[id.Name] = vals
			}
			continue
		}
		// Track <cmdVar>.Env = ... assignments on the constructed exec.Cmd.
		if sel, ok := asgn.Lhs[0].(*ast.SelectorExpr); ok && sel.Sel.Name == "Env" {
			if recv, ok := sel.X.(*ast.Ident); ok && cmdVar != "" && recv.Name == cmdVar {
				envVals = append(envVals, collectSliceStrings(asgn.Rhs[0], locals)...)
			}
		}
	}

	argSet := map[string]bool{}
	for _, a := range cmdArgs {
		argSet[a] = true
	}
	for _, flag := range requiredGitHardeningFlags {
		if !argSet[flag] {
			r.ReportAt(fn.Pos(), "gitCommand exec.Cmd args missing required read-only hardening flag %q", flag)
		}
	}
	for _, cfg := range requiredGitHardeningConfigs {
		if !containsPair(cmdArgs, "-c", cfg) {
			r.ReportAt(fn.Pos(), "gitCommand exec.Cmd args missing required read-only config pair \"-c\", %q", cfg)
		}
	}
	envSet := map[string]bool{}
	for _, e := range envVals {
		envSet[e] = true
	}
	for _, env := range requiredGitHardeningEnv {
		if !envSet[env] {
			r.ReportAt(fn.Pos(), "gitCommand exec.Cmd.Env missing required read-only hardening env %q", env)
		}
	}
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
				visited := map[string]bool{}
				foundGitCommand := false
				for _, pkg := range pkgs {
					for i, f := range pkg.Files {
						if f.IsTest {
							continue
						}
						visited[f.Rel] = true
						ast.Inspect(pkg.Syntax()[i], func(n ast.Node) bool {
							if fn, ok := n.(*ast.FuncDecl); ok && f.Rel == "internal/engine/repository.go" && fn.Name.Name == "gitCommand" {
								foundGitCommand = true
								inspectGitCommandHardening(r, fn)
							}
							call, ok := n.(*ast.CallExpr)
							if !ok {
								return true
							}
							callee := pkg.Callee(call)
							if callee == nil || callee.Pkg() == nil {
								return true
							}
							pkgPath := callee.Pkg().Path()
							name := callee.Name()
							site := f.Site(call.Pos())

							// 1. os/exec.Command* and syscall.Exec/ForkExec only inside internal/engine/repository.go:gitCommand,
							// and gitCommand must invoke the literal "git" executable directly.
							if (pkgPath == "os/exec" && (name == "Command" || name == "CommandContext")) ||
								(pkgPath == "syscall" && (name == "Exec" || name == "ForkExec" || name == "StartProcess")) ||
								(pkgPath == "os" && name == "StartProcess") {
								if site != "internal/engine/repository.go:gitCommand" {
									if !r.Exempt(site) {
										r.ReportAt(call.Pos(), "process execution %s.%s outside the Git door", pkgPath, name)
									}
								} else if pkgPath != "os/exec" || (name != "Command" && name != "CommandContext") {
									r.ReportAt(call.Pos(), "gitCommand must use os/exec.Command, not %s.%s", pkgPath, name)
								} else {
									binIdx := 0
									if name == "CommandContext" {
										binIdx = 1
									}
									if len(call.Args) <= binIdx {
										r.ReportAt(call.Pos(), "gitCommand invokes %s.%s without executable", pkgPath, name)
									} else if exe, ok := r.Go().ConstString(f, call.Args[binIdx]); !ok || exe != "git" {
										r.ReportAt(call.Pos(), "gitCommand executable must be literal \"git\", got %q", exe)
									}
								}
							}

							// 2. Every call to git(...) or gitCommand(...) must pass a literal read-only subcommand
							// and must not pass config/filter/textconv escape flags.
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
								for _, arg := range call.Args[1:] {
									if flag, ok := r.Go().ConstString(f, arg); ok {
										if forbiddenGitFlags[flag] || strings.HasPrefix(flag, "--textconv=") || strings.HasPrefix(flag, "--upload-pack=") {
											r.ReportAt(arg.Pos(), "%s passes forbidden Git flag %q", name, flag)
										}
									}
								}
							}
							return true
						})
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
							r.ReportAt(spec.Pos(), "%s: imports network package %s", f.Rel, p)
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
							callee := pkg.Callee(call)
							if callee == nil || callee.Pkg() == nil {
								return true
							}
							pkgPath := callee.Pkg().Path()
							name := callee.Name()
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
				invariants.Func("internal/docload", "Load"),
				invariants.Func("internal/docload", "LoadWithLimits"),
			},
			Check: func(r *invariants.Run) {
				pkgs := r.TypedPackages("internal/engine", "internal/graph", "internal/query")
				queryPkg := r.Go().Pkg("internal/query")
				fwPkg := r.Go().Pkg("internal/graph/frameworks")
				docloadPkg := r.Go().Pkg("internal/docload")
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
							callee := pkg.Callee(call)
							if callee == nil || callee.Pkg() == nil {
								return true
							}
							pkgPath := callee.Pkg().Path()
							name := callee.Name()
							isPolicyLoad := (pkgPath == queryPkg && name == "Load") ||
								(pkgPath == fwPkg && name == "Load") ||
								(pkgPath == docloadPkg && (name == "Load" || name == "LoadWithLimits"))
							if isPolicyLoad {
								site := f.Site(call.Pos())
								// Explicit CLI policy doors delegate YAML/JSON reading to docload.Load.
								if site == "internal/graph/frameworks/frameworks.go:Load" ||
									site == "internal/query/load.go:Load" {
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
