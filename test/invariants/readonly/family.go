// Package readonly holds invariants that keep thinmint analysis read-only.
package readonly

import (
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
	},
}
