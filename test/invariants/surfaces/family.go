// Package surfaces holds invariants over thinmint's capability matrix,
// registered language surfaces, and built-in framework tables.
package surfaces

import (
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/conformance"
	"github.com/paintedwolf-ai/thinmint/test/invariants"
)

const (
	beginMarker = "<!-- BEGIN GENERATED: thinmint languages --format markdown -->"
	endMarker   = "<!-- END GENERATED: thinmint languages --format markdown -->"
)

// CheckCapabilityMatrix validates that every surface declares extensions and a
// default framework, every (surface, capability) cell is either supported or
// explicitly reasoned, and neither any registered surface nor any shared
// capability collapses to all-unsupported.
func CheckCapabilityMatrix(mat invariants.Matrix) []string {
	var errs []string
	capSupported := make(map[string]int, len(mat.Capabilities))
	for _, s := range mat.Surfaces {
		if len(s.Extensions) == 0 {
			errs = append(errs, fmt.Sprintf("surface %s declares no file extensions", s.Name))
		}
		if strings.TrimSpace(s.DefaultFramework) == "" {
			errs = append(errs, fmt.Sprintf("surface %s declares no default framework", s.Name))
		}
		supportedOnSurface := 0
		for _, capInfo := range mat.Capabilities {
			st, ok := s.Capabilities[capInfo.ID]
			if !ok {
				errs = append(errs, fmt.Sprintf("surface %s missing capability %s", s.Name, capInfo.ID))
				continue
			}
			if st.Supported {
				supportedOnSurface++
				capSupported[capInfo.ID]++
			} else if strings.TrimSpace(st.Reason) == "" {
				errs = append(errs, fmt.Sprintf("surface %s capability %s is unsupported without a reason", s.Name, capInfo.ID))
			}
		}
		if len(mat.Capabilities) > 0 && supportedOnSurface == 0 {
			errs = append(errs, fmt.Sprintf("surface %s reports zero supported capabilities", s.Name))
		}
	}
	for _, capInfo := range mat.Capabilities {
		if len(mat.Surfaces) > 0 && capSupported[capInfo.ID] == 0 {
			errs = append(errs, fmt.Sprintf("capability %s has zero supporting surfaces", capInfo.ID))
		}
	}
	return errs
}

// Family is the surface-matrix invariant table.
var Family = invariants.Family{
	Name: "surfaces",
	Invariants: []invariants.Invariant{
		{
			Name:  "every-cell-is-supported-or-reasoned",
			Claim: "Each capability matrix cell states support or a reason, so gaps are visible across languages.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/graph", "Capabilities"),
				invariants.Func("internal/graph", "SurfacesWith"),
			},
			Check: func(r *invariants.Run) {
				mat := invariants.Capabilities(r.Corpus)
				r.Expect(len(mat.Surfaces), "registered surfaces")
				r.Expect(len(mat.Capabilities), "shared capabilities")

				for _, msg := range CheckCapabilityMatrix(mat) {
					r.Report("%s", msg)
				}
			},
		},
		{
			Name:  "analysis-doc-matches-matrix",
			Claim: "The analysis guide matches the capability matrix, so documented support tracks shipped support.",
			Anchors: []invariants.Anchor{
				invariants.File("docs/analysis.md"),
				invariants.Func("internal/graph", "CapabilityMatrixMarkdown"),
			},
			Check: func(r *invariants.Run) {
				doc := r.Text("docs/analysis.md")
				start := strings.Index(doc, beginMarker)
				end := strings.Index(doc, endMarker)
				if start < 0 || end < 0 || end <= start {
					r.Fatalf("docs/analysis.md is missing generated matrix markers")
				}
				got := strings.TrimSpace(doc[start+len(beginMarker) : end])
				want := strings.TrimSpace(graph.CapabilityMatrixMarkdown(invariants.Frameworks(r.Corpus)))
				if got != want {
					r.Report("docs/analysis.md capability table is out of sync with `thinmint languages --format markdown`")
				}
			},
		},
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
				for _, tbl := range fwSet.Tables {
					if len(tbl.Surfaces) == 0 {
						r.Report("framework table %s declares no surfaces", tbl.Framework)
					}
					for _, surf := range tbl.Surfaces {
						if !registered[surf] {
							r.Report("framework table %s references unregistered surface %q", tbl.Framework, surf)
						}
					}
					if len(tbl.Names) == 0 && tbl.Unlisted == nil && len(tbl.Bindings) == 0 {
						r.Report("framework table %s has no bindings or entries", tbl.Framework)
					}
				}
			},
		},
		{
			Name:  "capabilities-derived-from-conformance",
			Claim: "Published capabilities match conformance results, so language support follows measured behavior.",
			Anchors: []invariants.Anchor{
				invariants.Func("internal/graph", "EvaluateConformance"),
				invariants.Func("internal/graph/conformance", "Run"),
			},
			Check: func(r *invariants.Run) {
				rep := conformance.Run(invariants.Frameworks(r.Corpus))
				r.Expect(len(rep.Results), "conformance cell results")
				byKey := make(map[graph.ConformanceKey]graph.CapabilityStatus, len(rep.Results))
				for _, res := range rep.Results {
					byKey[graph.ConformanceKey{Capability: res.Capability, Surface: res.Surface}] = res.Status
				}
				for _, s := range rep.Surfaces {
					for _, c := range rep.Capabilities {
						got := s.Capabilities[c.ID]
						want := byKey[graph.ConformanceKey{Capability: c.ID, Surface: s.Name}]
						if got != want {
							r.Report("surface %s capability %s disagrees with conformance suite", s.Name, c.ID)
						}
					}
				}
			},
		},
	},
}
