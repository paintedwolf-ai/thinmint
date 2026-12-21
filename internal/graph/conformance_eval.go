package graph

import (
	"fmt"
	"maps"
	"strings"
	"sync"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// ConformanceResult records the evaluated capability status for one
// (capability, surface) cell produced by running the conformance suite.
type ConformanceResult struct {
	Capability string
	Surface    string
	Status     CapabilityStatus
}

var conformanceCache sync.Map // map[*fw.Set]map[string]map[string]CapabilityStatus

func lowerConformance(conventions *fw.Set, path, src string, support map[string]string) ([]*Test, error) {
	idx := &Index{Frameworks: conventions}
	tracked := make(map[string]bool, len(support)+1)
	for rel, content := range support {
		if err := idx.Add(rel, []byte(content)); err != nil {
			return nil, fmt.Errorf("add support %s: %w", rel, err)
		}
		tracked[rel] = true
	}
	if err := idx.Add(path, []byte(src)); err != nil {
		return nil, fmt.Errorf("add %s: %w", path, err)
	}
	tracked[path] = true
	lower := idx.Lowerer(tracked)
	return lower(path), nil
}

// EvaluateConformanceCell executes one conformance cell against conventions
// and returns its derived CapabilityStatus.
func EvaluateConformanceCell(capID string, cell ConformanceCell, conventions *fw.Set) CapabilityStatus {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	if strings.TrimSpace(cell.Unsupported) != "" {
		return unsupportedCapability(cell.Unsupported)
	}
	if cell.Path == "" || cell.Positive == "" || cell.Control == "" {
		return unsupportedCapability("missing conformance fixture for " + capID)
	}
	verify := cell.Verify
	if verify == nil {
		verify = defaultConformanceVerifier[capID]
	}
	if verify == nil {
		return unsupportedCapability("no conformance verifier registered for " + capID)
	}
	pos, err := lowerConformance(conventions, cell.Path, cell.Positive, cell.Support)
	if err != nil {
		return unsupportedCapability(fmt.Sprintf("conformance positive parse error (%s): %v", cell.Path, err))
	}
	if !verify(pos) {
		return unsupportedCapability(fmt.Sprintf("conformance positive fixture failed (%s)", cell.Path))
	}
	ctrl, err := lowerConformance(conventions, cell.Path, cell.Control, cell.Support)
	if err != nil {
		return unsupportedCapability(fmt.Sprintf("conformance control parse error (%s): %v", cell.Path, err))
	}
	if verify(ctrl) {
		return unsupportedCapability(fmt.Sprintf("conformance control fixture falsely satisfied verifier (%s)", cell.Path))
	}
	return supportedCapability()
}

// EvaluateConformance runs the primitive and convention conformance suite across
// every registered surface and shared capability, returning results in canonical
// (surface, capability) order.
func EvaluateConformance(conventions *fw.Set) []ConformanceResult {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	bySurface := conformanceCapabilities(conventions)
	caps := Capabilities()
	out := make([]ConformanceResult, 0, len(adapterOrder)*len(caps))
	for _, a := range adapterOrder {
		for _, c := range caps {
			out = append(out, ConformanceResult{
				Capability: c.ID,
				Surface:    a.name,
				Status:     bySurface[a.name][c.ID],
			})
		}
	}
	return out
}

func conformanceCapabilities(conventions *fw.Set) map[string]map[string]CapabilityStatus {
	if cached, ok := conformanceCache.Load(conventions); ok {
		return cached.(map[string]map[string]CapabilityStatus)
	}
	cells := ConformanceFixtures(conventions)
	caps := Capabilities()
	out := make(map[string]map[string]CapabilityStatus, len(adapterOrder))
	for _, a := range adapterOrder {
		perCap := make(map[string]CapabilityStatus, len(caps))
		for _, c := range caps {
			cell, ok := cells[ConformanceKey{Capability: c.ID, Surface: a.name}]
			if !ok {
				perCap[c.ID] = unsupportedCapability("no conformance fixture for " + c.ID + " on " + a.name)
				continue
			}
			perCap[c.ID] = EvaluateConformanceCell(c.ID, cell, conventions)
		}
		out[a.name] = perCap
	}
	conformanceCache.Store(conventions, out)
	return out
}

func cloneSurfaceCapabilities(src map[string]CapabilityStatus) map[string]CapabilityStatus {
	return maps.Clone(src)
}
