// Package readonly holds invariants that keep thinmint analysis read-only.
package readonly

import (
	"go/ast"
	"go/build"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/snib"
	"github.com/paintedwolf-ai/snib/arch"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

var productionScope = arch.Packages("./...").Except("test/...")

var processExecTargets = []invariants.Identity{
	{Pkg: "os/exec", Name: "Command"},
	{Pkg: "os/exec", Name: "CommandContext"},
	{Pkg: "syscall", Name: "Exec"},
	{Pkg: "syscall", Name: "ForkExec"},
	{Pkg: "syscall", Name: "StartProcess"},
	{Pkg: "os", Name: "StartProcess"},
}

var forbiddenProcessPackages = []string{
	"C",
	"syscall",
	"plugin",
	"golang.org/x/sys",
}

var forbiddenNetworkPackages = []string{
	"net",
	"net/http",
	"net/rpc",
	"net/smtp",
	"net/textproto",
	"crypto/tls",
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
	{Pkg: "os", Name: "NewFile"},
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

func isSubpackage(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+"/")
}

func isNetworkPackage(p string) bool {
	if p == "net" {
		return true
	}
	for _, known := range forbiddenNetworkPackages[1:] {
		if isSubpackage(p, known) {
			return true
		}
	}
	return false
}

func forbiddenProcessImport(rel, p string) bool {
	if p == "os/exec" {
		return rel != "internal/core/git.go"
	}
	for _, pkg := range forbiddenProcessPackages {
		if isSubpackage(p, pkg) {
			return true
		}
	}
	return false
}

func matchesAnyContext(root, rel string, contexts []snib.BuildContext) (bool, error) {
	dir := filepath.Join(root, filepath.FromSlash(path.Dir(rel)))
	name := path.Base(rel)
	for _, bc := range contexts {
		ctx := build.Default
		ctx.GOOS = bc.GOOS
		ctx.GOARCH = bc.GOARCH
		ctx.BuildTags = bc.Tags
		ctx.CgoEnabled = bc.Cgo
		match, err := ctx.MatchFile(dir, name)
		if err != nil {
			return false, err
		}
		if match {
			return true, nil
		}
	}
	return false, nil
}

// Family is the read-only invariant table.
var Family = invariants.Family{
	Name: "read-only",
	Invariants: []invariants.Invariant{
		{
			Name:    "no-network-imports",
			Claim:   "Production files cannot import network clients, so analysis stays local.",
			Anchors: []invariants.Anchor{invariants.Package("internal/core")},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, ".") {
					if strings.HasPrefix(f.Rel, "test/") {
						continue
					}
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
			Anchors: []invariants.Anchor{invariants.Package("internal/core")},
			Check: func(r *invariants.Run) {
				arch.ForbidReferences(r, "filesystem_writes", productionScope, forbiddenWriteTargets...)
			},
		},
		{
			Name:    "platforms-are-covered",
			Claim:   "Every production Go file matches at least one build context in invariants.Layout.Contexts.",
			Anchors: []invariants.Anchor{invariants.Package("internal/core")},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, ".") {
					if strings.HasPrefix(f.Rel, "test/") {
						continue
					}
					matched, err := matchesAnyContext(r.Corpus.Root(), f.Rel, invariants.Layout.Contexts)
					if err != nil {
						r.Fatalf("match build context for %s: %v", f.Rel, err)
					}
					if !matched {
						r.ReportAt(f.Syntax().Package, invariants.ID{Call: "platform_coverage", Finding: "uncovered_file", Key: f.Rel}, "matches no build context in invariants.Layout.Contexts")
					}
				}
			},
		},
		{
			Name:  "processes-go-through-the-git-door",
			Claim: "Only gitCommand starts processes, so analysis cannot run arbitrary programs.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/core", "gitCommand"),
			},
			Check: func(r *invariants.Run) {
				for _, f := range r.GoFiles(invariants.Production, ".") {
					if strings.HasPrefix(f.Rel, "test/") {
						continue
					}
					for _, spec := range f.Syntax().Imports {
						p, err := strconv.Unquote(spec.Path.Value)
						if err != nil {
							continue
						}
						if forbiddenProcessImport(f.Rel, p) {
							r.ReportAt(spec.Pos(), invariants.ID{Call: "git_door_imports", Finding: "forbidden_import", Key: f.Rel + ":" + p}, "imports %s", p)
						}
					}
				}
				corePkg := r.Go().Pkg("internal/core")
				arch.ExclusiveOwner(r, "git_door_exec", productionScope, processExecTargets,
					arch.Func(invariants.Identity{Pkg: corePkg, Name: "gitCommand"}, "permanent: gitCommand starts Git with a restricted environment and fixed executable."),
				)
				for _, f := range r.GoFiles(invariants.Production, ".") {
					if f.Rel != "internal/core/git.go" {
						continue
					}
					for _, decl := range f.Syntax().Decls {
						var target ast.Node
						switch d := decl.(type) {
						case *ast.FuncDecl:
							if d.Recv == nil && d.Name.Name == "gitCommand" {
								continue
							}
							target = d.Body
						default:
							target = d
						}
						if target == nil {
							continue
						}
						r.RefsTo(f, target, func(ref invariants.Reference) {
							r.ReportAt(ref.Pos, invariants.ID{Call: "git_door_cmd", Finding: "forbidden_cmd", Key: f.Site(ref.Pos) + ":os/exec.Cmd"}, "references os/exec.Cmd outside gitCommand")
						}, invariants.Identity{Pkg: "os/exec", Name: "Cmd"})
					}
				}
			},
		},
	},
}
