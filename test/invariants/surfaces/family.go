// Package surfaces checks that framework tables use registered surfaces.
package surfaces

import "github.com/paintedwolf-ai/thinmint/test/invariants"

// Family is the language surface invariant table.
var Family = invariants.Family{
	Name: "surfaces",
	Invariants: []invariants.Invariant{
		{
			Name:  "framework-tables-bind-registered-surfaces",
			Claim: "Framework tables bind registered surfaces and specify entries, so adapters can use their conventions.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/frameworks", "Builtin"),
			},
			Check: func(r *invariants.Run) {
				registered := map[string]bool{}
				for _, s := range invariants.Surfaces(r.Corpus) {
					registered[s] = true
				}
				fwSet := invariants.Frameworks(r.Corpus)
				tables := fwSet.Tables()
				r.Expect(len(tables), "built-in framework tables")
				pos := r.FuncDecl("internal/frameworks", "Builtin").Pos()
				for _, tbl := range tables {
					if len(tbl.Surfaces) == 0 {
						r.ReportAt(pos, invariants.ID{Call: "surface_bindings", Finding: "missing_surfaces", Key: tbl.Name + ":surfaces"}, "framework table %s declares no surfaces", tbl.Name)
					}
					for _, surf := range tbl.Surfaces {
						if !registered[surf] {
							r.ReportAt(pos, invariants.ID{Call: "surface_bindings", Finding: "unregistered_surface", Key: tbl.Name + ":" + surf}, "framework table %s references unregistered surface %q", tbl.Name, surf)
						}
					}
				}
			},
		},
	},
}
