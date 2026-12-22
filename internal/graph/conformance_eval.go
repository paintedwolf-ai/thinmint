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

var (
	builtinConformanceOnce      sync.Once
	builtinConformanceCaps      map[string]map[string]CapabilityStatus
	builtinConstructSupportOnce sync.Once
	builtinConstructSupport     map[string]map[string]CapabilityStatus
)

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
// and returns its derived CapabilityStatus. Both positive and control fixtures
// must be discovered and satisfy their explicit verifiers so missing
// declarations, lost checks, or unrelated parse losses cannot pass a control.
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
	verifyControl := cell.VerifyControl
	if verifyControl == nil {
		verifyControl = defaultConformanceControlVerifier[capID]
	}
	if verifyControl == nil {
		return unsupportedCapability("no conformance control verifier registered for " + capID)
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
	if !verifyControl(ctrl) {
		return unsupportedCapability(fmt.Sprintf("conformance control fixture failed explicit control check (%s)", cell.Path))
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
	if conventions == nil || conventions == fw.Builtin() {
		builtinConformanceOnce.Do(func() {
			builtinConformanceCaps = computeConformanceCapabilities(fw.Builtin())
		})
		return builtinConformanceCaps
	}
	return computeConformanceCapabilities(conventions)
}

func computeConformanceCapabilities(conventions *fw.Set) map[string]map[string]CapabilityStatus {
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
	return out
}

func cloneSurfaceCapabilities(src map[string]CapabilityStatus) map[string]CapabilityStatus {
	return maps.Clone(src)
}

type ConformanceKey struct {
	Capability string
	Surface    string
}

// ConformanceCell holds either a paired positive + control fixture exercising
// one (capability, surface) cell, or the recorded unsupported reason matching
// the adapter's registration.
type ConformanceCell struct {
	Unsupported   string
	Support       map[string]string
	Path          string
	Positive      string
	Control       string
	Verify        func(tests []*Test) bool
	VerifyControl func(tests []*Test) bool
}

func hasAnyCheckOfKind(tests []*Test, kind string) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind == kind {
				return true
			}
		}
	}
	return false
}

func hasEqualLiterals(tests []*Test, a, b string) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind == "equal" && len(c.Operands) >= 2 &&
				c.Operands[0] != nil && c.Operands[1] != nil &&
				c.Operands[0].Raw == a && c.Operands[1].Raw == b {
				return true
			}
		}
	}
	return false
}

func hasCheckCallLiteral(tests []*Test, checkKind, callName, literal string) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind != checkKind || len(c.Operands) < 2 {
				continue
			}
			a, b := c.Operands[0], c.Operands[1]
			if a != nil && b != nil && a.Name == callName && b.Raw == literal {
				return true
			}
		}
	}
	return false
}

func hasEqualCallLiteral(tests []*Test, callName, literal string) bool {
	return hasCheckCallLiteral(tests, "equal", callName, literal)
}

func hasEqualAwaitedCallLiteral(tests []*Test, callName, literal string) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind != "equal" || len(c.Operands) < 2 {
				continue
			}
			a, b := c.Operands[0], c.Operands[1]
			if a.Name == "await" && len(a.Args) == 1 && a.Args[0].Name == callName && b.Raw == literal {
				return true
			}
		}
	}
	return false
}

func hasExactUnknownCall(tests []*Test, callName string) bool {
	for _, x := range tests {
		for _, u := range x.Unknowns {
			if u.Call != nil && u.Call.Name == callName {
				return true
			}
		}
	}
	return false
}

func hasFlowEdgeToCheck(tests []*Test, fromName, toName, edgeKind, literal string) bool {
	if len(tests) != 1 {
		return false
	}
	t := tests[0]
	var target *Value
	for _, c := range t.Checks {
		if c.Kind != "equal" || len(c.Operands) < 2 {
			continue
		}
		a, b := c.Operands[0], c.Operands[1]
		if a.Name == toName && b.Raw == literal {
			target = a
			break
		}
		if b.Name == toName && a.Raw == literal {
			target = b
			break
		}
	}
	if target == nil {
		return false
	}
	for _, e := range t.Flows {
		if e != nil && e.Kind == edgeKind && e.To == target && e.From != nil && e.From.Name == fromName {
			return true
		}
	}
	return false
}

func verifyReceiverMethod(callName, checkKind string, wantProduction bool) func(tests []*Test) bool {
	return func(tests []*Test) bool {
		if len(tests) != 1 || !hasCheckCallLiteral(tests, checkKind, callName, "2") {
			return false
		}
		for _, op := range tests[0].Operations {
			if op.Name != callName {
				continue
			}
			if wantProduction && op.Target != "" && op.Production {
				return true
			}
			if !wantProduction && op.Target == "" && !op.Production {
				return true
			}
		}
		return false
	}
}

func verifyCheckControl(callName string) func(tests []*Test) bool {
	return func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) == 0 && hasExactUnknownCall(tests, callName)
	}
}

func verifyProjectionControl(callName string) func(tests []*Test) bool {
	return func(tests []*Test) bool {
		return len(tests) == 1 && hasCheckCallLiteral(tests, "equal", callName, "2")
	}
}

func hasMessageProjection(tests []*Test) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind != "equal" {
				continue
			}
			for _, op := range c.Operands {
				for _, src := range x.Values {
					if MessageOf(op, src) {
						return true
					}
				}
			}
		}
	}
	return false
}

func verifyMessageControl(callName, literal string) func(tests []*Test) bool {
	return func(tests []*Test) bool {
		return len(tests) == 1 && hasCheckCallLiteral(tests, "equal", callName, literal)
	}
}

func verifyLookupControl(callName, literal string) func(tests []*Test) bool {
	return func(tests []*Test) bool {
		return len(tests) == 1 && hasCheckCallLiteral(tests, "equal", callName, literal)
	}
}

func hasDetachedRegion(tests []*Test) bool {
	for _, x := range tests {
		for _, r := range x.Regions {
			if r.Kind == "detached" {
				return true
			}
		}
	}
	return false
}

func hasBodyRegion(tests []*Test) bool {
	for _, x := range tests {
		for _, r := range x.Regions {
			if r.Kind == "body" {
				return true
			}
		}
	}
	return false
}

func hasPathWithEqualCheck(tests []*Test) bool {
	for _, x := range tests {
		for _, p := range x.Paths {
			for _, c := range p.Checks {
				if c.Kind == "equal" {
					return true
				}
			}
		}
	}
	return false
}

func hasUncheckedPassingPath(tests []*Test) bool {
	for _, x := range tests {
		for _, p := range x.Paths {
			if x.IsPathSuccessful(p) && len(p.Checks) == 0 {
				return true
			}
		}
	}
	return false
}

func hasInteractionCheck(tests []*Test) bool {
	for _, x := range tests {
		for _, c := range x.Checks {
			if c.Kind == "interaction" {
				return true
			}
		}
	}
	return false
}

// defaultConformanceVerifier returns the shared behavioral predicate for each
// capability: true on Positive, false on Control.
var defaultConformanceVerifier = map[string]func(tests []*Test) bool{
	"declarations": func(tests []*Test) bool {
		return len(tests) == 1 && !tests[0].Skipped
	},
	"checks": func(tests []*Test) bool {
		return hasEqualCallLiteral(tests, "f", "3")
	},
	"fatality": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Paths) > 0 && !hasPathWithEqualCheck(tests)
	},
	"setup_scope": func(tests []*Test) bool {
		return hasEqualCallLiteral(tests, "f", "3")
	},
	"declared_rows": func(tests []*Test) bool {
		return len(tests) >= 2 && hasEqualCallLiteral(tests, "f", "2") && hasEqualCallLiteral(tests, "f", "4")
	},
	"branches_and_loops": func(tests []*Test) bool {
		return len(tests) == 1 && hasUncheckedPassingPath(tests)
	},
	"value_flow": func(tests []*Test) bool {
		return hasFlowEdgeToCheck(tests, "f", "g", "result_consumer", "3")
	},
	"interactions": func(tests []*Test) bool {
		return len(tests) == 1 && hasInteractionCheck(tests)
	},
	"receiver_methods": verifyReceiverMethod("c.total", "equal", true),
	"expected_failures": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if x.IsBroadFailure(c) {
					return true
				}
			}
		}
		return false
	},
	"settlement": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if x.IsUnsettled(c) {
					return true
				}
			}
		}
		return false
	},
	"snapshots": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Variant == "snapshot" {
					return true
				}
			}
		}
		return false
	},
	"tolerances": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if len(c.Operands) < 2 || c.Operands[0] == nil || c.Operands[1] == nil {
					continue
				}
				if c.Operands[0].Name != "f" {
					continue
				}
				if x.Lang == "py" {
					// Python's numpy assert_allclose(f(1), 3.0) uses implicit default rtol/atol
					// with exact 2-operand (actual, expected) binding.
					if c.Kind == "allclose" && len(c.Operands) == 2 && c.Operands[1].Raw == "3.0" {
						return true
					}
					continue
				}
				// Explicit-delta surfaces (Go, PHP, C++, JS/TS/TSX) must bind actual, expected,
				// and the explicit 0.1 tolerance operand at index 2 on an allclose check.
				expectedOK := c.Operands[1].Raw == "3" || c.Operands[1].Raw == "3.0"
				if c.Kind == "allclose" && expectedOK && len(c.Operands) == 3 && c.Operands[2] != nil && c.Operands[2].Raw == "0.1" {
					return true
				}
			}
		}
		return false
	},
	"lenient_marks": func(tests []*Test) bool {
		return len(tests) == 1 && tests[0].LenientMark
	},
	"ambient_reads": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if v.Ambient {
					return true
				}
			}
		}
		return false
	},
	"regions_and_exits": func(tests []*Test) bool {
		if len(tests) != 1 {
			return false
		}
		hasNonBodyRegion := false
		for _, r := range tests[0].Regions {
			if r.Kind == "branch" || r.Kind == "loop" || r.Kind == "handler" {
				hasNonBodyRegion = true
				break
			}
		}
		hasExit := false
		for _, ex := range tests[0].Exits {
			if ex.Kind == "return" || ex.Kind == "throw" || ex.Kind == "fail" {
				hasExit = true
				break
			}
		}
		return hasNonBodyRegion && hasExit
	},
	"unknowns": func(tests []*Test) bool {
		return len(tests) == 1 && hasExactUnknownCall(tests, "mystery")
	},
	"size_projections": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if SizeOf(v) != nil {
					return true
				}
			}
		}
		return false
	},
	"message_projections": hasMessageProjection,
	"nullable_lookups": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if NullableLookup(v) {
					return true
				}
			}
		}
		return false
	},
	"auto_member_doubles": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if len(c.Operands) > 0 {
					v := c.Operands[0]
					if v.Double && v.DoubleAutoMembers && !v.DoubleConfigured && (v.Origin == nil || v.Origin.Configuration == nil) {
						return true
					}
				}
			}
		}
		return false
	},
	"target_patching": func(tests []*Test) bool {
		for _, x := range tests {
			for _, call := range x.Operations {
				for _, patch := range x.Operations {
					if replaced, known := Replaces(patch, call); replaced && known {
						return true
					}
				}
			}
		}
		return false
	},
	"reversible_projections": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if v.Reversible {
					return true
				}
			}
		}
		return false
	},
	"universal_quantifiers": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if len(c.Operands) > 0 && c.Operands[0].Kind == "quantifier" {
					return true
				}
			}
		}
		return false
	},
	"membership_probes": func(tests []*Test) bool {
		for _, x := range tests {
			for _, op := range x.Operations {
				if op.Membership != nil {
					return true
				}
			}
		}
		return false
	},
	"text_boundaries": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Kind == "prefix" || c.Kind == "suffix" {
					return true
				}
			}
		}
		return false
	},
	"truncating_loop": func(tests []*Test) bool {
		for _, x := range tests {
			for _, l := range x.Loops {
				if l.Truncating {
					return true
				}
			}
		}
		return false
	},
	"parameter_uses": func(tests []*Test) bool {
		if len(tests) < 2 {
			return false
		}
		for _, x := range tests {
			for _, op := range x.Operations {
				for _, arg := range op.Arguments {
					for _, p := range x.Parameters {
						if p == arg && !p.Unknown {
							return true
						}
					}
				}
			}
		}
		return false
	},
	"handlers": func(tests []*Test) bool {
		for _, x := range tests {
			for _, r := range x.Regions {
				if r.Kind == "handler" {
					return true
				}
			}
		}
		return false
	},
	"sequence_literals": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if v.ShapeKind == SequenceLiteral {
					return true
				}
			}
		}
		return false
	},
	"normalized_equality": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Kind == "equal" && len(c.Operands) == 2 {
					v := c.Operands[0]
					if len(v.Args) == 1 && (v.NormalizerKind == NormalizerSet || v.NormalizerKind == NormalizerOrder) {
						return true
					}
				}
			}
		}
		return false
	},
	"typed_observations": func(tests []*Test) bool {
		return hasAnyCheckOfKind(tests, "type")
	},
	"configured_doubles": func(tests []*Test) bool {
		for _, x := range tests {
			for _, op := range x.Operations {
				if op.Configuration != nil {
					return true
				}
			}
		}
		return false
	},
	"wildcard_interactions": func(tests []*Test) bool {
		for _, x := range tests {
			for _, c := range x.Checks {
				if c.Kind != "interaction" {
					continue
				}
				for _, op := range c.Operands {
					if op != nil && op.Wildcard {
						return true
					}
				}
			}
		}
		return false
	},
	"block_expected_failure": func(tests []*Test) bool {
		for _, x := range tests {
			for _, r := range x.Regions {
				if r.Kind == "expected_failure" && r.Variant == "block" {
					return true
				}
			}
		}
		return false
	},
	"collection_literals": func(tests []*Test) bool {
		for _, x := range tests {
			for _, v := range x.Values {
				if v != nil && v.Kind == "collection" && len(v.Args) >= 2 {
					return true
				}
			}
		}
		return false
	},
}

// defaultConformanceControlVerifier requires every control fixture to prove
// test discovery and the specific control relation or explicit unknown rather
// than passing vacuously when a declaration, binding, or check is lost.
var defaultConformanceControlVerifier = map[string]func(tests []*Test) bool{
	"declarations": func(tests []*Test) bool {
		return len(tests) == 1 && tests[0].Skipped
	},
	"checks": verifyCheckControl("checkEqual"),
	"fatality": func(tests []*Test) bool {
		return len(tests) == 1 && hasPathWithEqualCheck(tests)
	},
	"setup_scope": func(tests []*Test) bool {
		return len(tests) >= 1 && hasEqualLiterals(tests, "3", "3")
	},
	"declared_rows": func(tests []*Test) bool {
		return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "2")
	},
	"branches_and_loops": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Paths) > 0 && len(tests[0].Checks) >= 1 && !hasUncheckedPassingPath(tests)
	},
	"value_flow": func(tests []*Test) bool {
		return len(tests) == 1 && hasEqualLiterals(tests, "3", "3")
	},
	"interactions": func(tests []*Test) bool {
		return len(tests) == 1 && (len(tests[0].Checks) >= 1 || len(tests[0].Operations) >= 1) && !hasInteractionCheck(tests)
	},
	"receiver_methods": verifyReceiverMethod("c.total", "equal", false),
	"expected_failures": func(tests []*Test) bool {
		return len(tests) == 1 && hasAnyCheckOfKind(tests, "throws")
	},
	"settlement": func(tests []*Test) bool {
		return len(tests) == 1 && !hasDetachedRegion(tests) && hasEqualAwaitedCallLiteral(tests, "fetch", "3")
	},
	"snapshots": func(tests []*Test) bool {
		return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3")
	},
	"tolerances": func(tests []*Test) bool {
		return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3")
	},
	"lenient_marks": func(tests []*Test) bool {
		return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3") && !tests[0].LenientMark
	},
	"ambient_reads": func(tests []*Test) bool {
		return len(tests) >= 1 && len(tests[0].Checks) >= 1
	},
	"regions_and_exits": func(tests []*Test) bool {
		return len(tests) == 1 && hasBodyRegion(tests) && hasEqualCallLiteral(tests, "f", "3")
	},
	"unknowns": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Unknowns) == 0 && hasEqualLiterals(tests, "1", "1")
	},
	"size_projections":    verifyProjectionControl("xs.custom"),
	"message_projections": verifyMessageControl("err.custom", `"boom"`),
	"nullable_lookups":    verifyLookupControl("document.custom", "1"),
	"auto_member_doubles": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1
	},
	"target_patching": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1
	},
	"reversible_projections": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1
	},
	"universal_quantifiers": func(tests []*Test) bool {
		return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3")
	},
	"membership_probes": func(tests []*Test) bool {
		return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3")
	},
	"text_boundaries": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1 && hasAnyCheckOfKind(tests, "equal")
	},
	"truncating_loop": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Loops) >= 1 && !tests[0].Loops[0].Truncating
	},
	"parameter_uses": func(tests []*Test) bool {
		return len(tests) >= 2 && len(tests[0].Parameters) >= 2 && len(tests[0].Operations) >= 1 && len(tests[0].Checks) >= 1
	},
	"handlers": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1
	},
	"sequence_literals": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1
	},
	"normalized_equality": func(tests []*Test) bool {
		return len(tests) == 1 && hasAnyCheckOfKind(tests, "equal")
	},
	"typed_observations": func(tests []*Test) bool {
		return len(tests) == 1 && hasAnyCheckOfKind(tests, "equal")
	},
	"configured_doubles": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1
	},
	"wildcard_interactions": func(tests []*Test) bool {
		return len(tests) == 1 && hasAnyCheckOfKind(tests, "interaction")
	},
	"block_expected_failure": func(tests []*Test) bool {
		return len(tests) == 1 && len(tests[0].Checks) >= 1
	},
	"collection_literals": func(tests []*Test) bool {
		if len(tests) != 1 || len(tests[0].Checks) == 0 {
			return false
		}
		for _, v := range tests[0].Values {
			if v != nil && v.Kind == "collection" {
				return false
			}
		}
		if hasExactUnknownCall(tests, "fetch") {
			return true
		}
		for _, v := range tests[0].Values {
			if v != nil && v.Kind == "call" && v.Name == "fetch" {
				return true
			}
		}
		return false
	},
}
