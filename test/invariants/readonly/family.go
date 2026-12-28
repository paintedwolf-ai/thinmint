// Package readonly holds invariants that keep thinmint analysis read-only.
package readonly

import (
	"strconv"
	"strings"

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
			Check: checkProcessesGoThroughGitDoor,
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
