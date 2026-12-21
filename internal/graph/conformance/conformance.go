// Package conformance exposes thinmint's primitive and convention conformance
// suite over all registered language surfaces. Capability matrices reported by
// `thinmint languages` and verified by SI06 are derived from these results.
package conformance

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// Report holds the full conformance evaluation across all registered surfaces
// and shared capabilities.
type Report struct {
	Surfaces     []graph.SurfaceInfo
	Capabilities []graph.CapabilityInfo
	Results      []graph.ConformanceResult
}

// Run executes the conformance suite against conventions (defaulting to
// fw.Builtin()) and returns the derived surface capability report.
func Run(conventions *fw.Set) Report {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	return Report{
		Surfaces:     graph.SurfacesWith(conventions),
		Capabilities: graph.Capabilities(),
		Results:      graph.EvaluateConformance(conventions),
	}
}

// CheckSurface returns the conformance results for one registered surface.
func CheckSurface(surface string, conventions *fw.Set) []graph.ConformanceResult {
	var out []graph.ConformanceResult
	for _, res := range Run(conventions).Results {
		if res.Surface == surface {
			out = append(out, res)
		}
	}
	return out
}
