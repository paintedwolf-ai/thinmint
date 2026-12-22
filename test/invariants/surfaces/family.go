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
				invariants.Func("internal/graph/frameworks", "Builtin"),
			},
			Check: func(r *invariants.Run) {
				mat := invariants.Capabilities(r.Corpus)
				registered := make(map[string]bool, len(mat.Surfaces))
				for _, s := range mat.Surfaces {
					registered[s.Name] = true
				}
				fwSet := invariants.Frameworks(r.Corpus)
				r.Expect(len(fwSet.Tables), "built-in framework tables")
				pos := r.FuncDecl("internal/graph/frameworks", "Builtin").Pos()
				for _, tbl := range fwSet.Tables {
					if len(tbl.Surfaces) == 0 {
						r.ReportAt(pos, tbl.Framework+":surfaces", "framework table %s declares no surfaces", tbl.Framework)
					}
					for _, surf := range tbl.Surfaces {
						if !registered[surf] {
							r.ReportAt(pos, tbl.Framework+":"+surf, "framework table %s references unregistered surface %q", tbl.Framework, surf)
						}
					}
					if len(tbl.Names) == 0 && tbl.Unlisted == nil && len(tbl.Bindings) == 0 {
						r.ReportAt(pos, tbl.Framework+":bindings", "framework table %s has no bindings or entries", tbl.Framework)
					}
				}
			},
		},
	},
}
