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
	builtinConformanceOnce sync.Once
	builtinConformanceCaps map[string]map[string]CapabilityStatus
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
				((c.Operands[0].Raw == a && c.Operands[1].Raw == b) ||
					(c.Operands[0].Raw == b && c.Operands[1].Raw == a)) {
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
			if (a.Name == callName && b.Raw == literal) || (b.Name == callName && a.Raw == literal) {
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
				if c.Kind == "allclose" || (c.Kind == "equal" && len(c.Operands) >= 3) {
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
}

func addPrimitiveConformanceCells(cells map[ConformanceKey]ConformanceCell) {
	// regions_and_exits: Positive has a branch + early return/fail exit; Control is straight-line.
	// unknowns: Positive calls an unresolved external helper; Control checks a known literal.
	// size_projections: Positive uses a proven standard collection/text receiver; Control calls a non-size method.
	// message_projections: Positive uses a standard error/value message projection; Control calls a non-message method.
	// nullable_lookups: Positive uses a proven standard nullable lookup; Control calls an unrelated method.
	webCells := func(surface, ext string) {
		p := func(stem string) string { return stem + ".test." + ext }
		cells[ConformanceKey{"regions_and_exits", surface}] = ConformanceCell{
			Path:     p("regions"),
			Positive: `test("regions", () => { if (flag) { return } expect(f(1)).toBe(3) })`,
			Control:  `test("regions", () => { expect(f(1)).toBe(3) })`,
		}
		cells[ConformanceKey{"unknowns", surface}] = ConformanceCell{
			Path:     p("unknowns"),
			Positive: `test("unk", () => { mystery(); expect(f(1)).toBe(3) })`,
			Control:  `test("known", () => { expect(1).toBe(1) })`,
		}
		cells[ConformanceKey{"size_projections", surface}] = ConformanceCell{
			Path:     p("size"),
			Positive: `test("size", () => { const xs = [1, 2]; expect(xs.length).toBe(2) })`,
			Control:  `test("size", () => { const xs = [1, 2]; expect(xs.custom()).toBe(2) })`,
		}
		cells[ConformanceKey{"message_projections", surface}] = ConformanceCell{
			Path:     p("msg"),
			Positive: `test("msg", () => { const err = f(1); expect(err.message).toBe("boom") })`,
			Control:  `test("msg", () => { const err = f(1); expect(err.custom()).toBe("boom") })`,
		}
		cells[ConformanceKey{"nullable_lookups", surface}] = ConformanceCell{
			Path:     p("lookup"),
			Positive: `test("lookup", () => { expect(document.querySelector(".item")).toBe(1) })`,
			Control:  `test("lookup", () => { expect(document.custom(".item")).toBe(1) })`,
		}
	}
	webCells("js", "js")
	webCells("ts", "ts")
	webCells("tsx", "tsx")

	cells[ConformanceKey{"regions_and_exits", "go"}] = ConformanceCell{
		Path:     "regions_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestR(t *testing.T) {\n\tif flag {\n\t\treturn\n\t}\n\tif f(1) != 3 {\n\t\tt.Fatal()\n\t}\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestR(t *testing.T) {\n\tif f(1) != 3 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
	}
	cells[ConformanceKey{"unknowns", "go"}] = ConformanceCell{
		Path:     "unk_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestU(t *testing.T) {\n\tmystery()\n\tif f(1) != 3 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestU(t *testing.T) {\n\tif 1 != 1 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
	}
	cells[ConformanceKey{"size_projections", "go"}] = ConformanceCell{
		Path:          "size_test.go",
		Positive:      "package p\nimport \"testing\"\nfunc TestP(t *testing.T) {\n\txs := []int{1, 2}\n\tif len(xs) != 2 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
		Control:       "package p\nimport \"testing\"\nfunc TestP(t *testing.T) {\n\txs := []int{1, 2}\n\tif custom(xs) != 2 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
		VerifyControl: verifyProjectionControl("custom"),
	}
	cells[ConformanceKey{"message_projections", "go"}] = ConformanceCell{
		Path:          "msg_test.go",
		Positive:      "package p\nimport \"testing\"\nfunc TestM(t *testing.T) {\n\terr := f(1)\n\tif err.Error() != \"boom\" {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
		Control:       "package p\nimport \"testing\"\nfunc TestM(t *testing.T) {\n\terr := f(1)\n\tif err.Custom() != \"boom\" {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
		VerifyControl: verifyMessageControl("err.Custom", `"boom"`),
	}

	cells[ConformanceKey{"regions_and_exits", "py"}] = ConformanceCell{
		Path:     "test_regions.py",
		Positive: "def test_r(flag):\n    if flag:\n        return\n    assert f(1) == 3\n",
		Control:  "def test_r():\n    assert f(1) == 3\n",
	}
	cells[ConformanceKey{"unknowns", "py"}] = ConformanceCell{
		Path:     "test_unk.py",
		Positive: "def test_u():\n    mystery()\n    assert f(1) == 3\n",
		Control:  "def test_u():\n    assert 1 == 1\n",
	}
	cells[ConformanceKey{"size_projections", "py"}] = ConformanceCell{
		Path:          "test_size.py",
		Positive:      "def test_p():\n    xs = [1, 2]\n    assert len(xs) == 2\n",
		Control:       "def test_p():\n    xs = [1, 2]\n    assert custom(xs) == 2\n",
		VerifyControl: verifyProjectionControl("custom"),
	}
	cells[ConformanceKey{"message_projections", "py"}] = ConformanceCell{
		Path:          "test_msg.py",
		Positive:      "def test_m():\n    err = f(1)\n    assert str(err) == \"boom\"\n",
		Control:       "def test_m():\n    err = f(1)\n    assert custom(err) == \"boom\"\n",
		VerifyControl: verifyMessageControl("custom", `"boom"`),
	}
	cells[ConformanceKey{"nullable_lookups", "py"}] = ConformanceCell{
		Path:          "test_lookup.py",
		Positive:      "def test_l():\n    m = {}\n    assert m.get(\"k\") == 1\n",
		Control:       "def test_l():\n    m = {}\n    assert m.custom(\"k\") == 1\n",
		VerifyControl: verifyLookupControl("m.custom", "1"),
	}

	cells[ConformanceKey{"regions_and_exits", "rs"}] = ConformanceCell{
		Path:     "regions_test.rs",
		Positive: "#[test]\nfn test_r() {\n    if flag {\n        return;\n    }\n    assert_eq!(f(1), 3);\n}\n",
		Control:  "#[test]\nfn test_r() {\n    assert_eq!(f(1), 3);\n}\n",
	}
	cells[ConformanceKey{"unknowns", "rs"}] = ConformanceCell{
		Path:     "unk_test.rs",
		Positive: "#[test]\nfn test_u() {\n    mystery();\n    assert_eq!(f(1), 3);\n}\n",
		Control:  "#[test]\nfn test_u() {\n    assert_eq!(1, 1);\n}\n",
	}
	cells[ConformanceKey{"size_projections", "rs"}] = ConformanceCell{
		Path:     "size_test.rs",
		Positive: "#[test]\nfn test_p() {\n    let xs: Vec<i32> = load_cases();\n    assert_eq!(xs.len(), 2);\n}\n",
		Control:  "#[test]\nfn test_p() {\n    let xs: Vec<i32> = load_cases();\n    assert_eq!(xs.custom(), 2);\n}\n",
	}
	cells[ConformanceKey{"message_projections", "rs"}] = ConformanceCell{
		Path:     "msg_test.rs",
		Positive: "#[test]\nfn test_m() {\n    let err = f(1);\n    assert_eq!(err.to_string(), \"boom\");\n}\n",
		Control:  "#[test]\nfn test_m() {\n    let err = f(1);\n    assert_eq!(err.custom(), \"boom\");\n}\n",
	}

	cells[ConformanceKey{"regions_and_exits", "java"}] = ConformanceCell{
		Path:     "RegionsTest.java",
		Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void t() { if (flag) { return; } assertEquals(3, f(1)); }\n}\n",
		Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RegionsTest {\n  @Test void t() { assertEquals(3, f(1)); }\n}\n",
	}
	cells[ConformanceKey{"unknowns", "java"}] = ConformanceCell{
		Path:     "UnkTest.java",
		Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass UnkTest {\n  @Test void t() { mystery(); assertEquals(3, f(1)); }\n}\n",
		Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass UnkTest {\n  @Test void t() { assertEquals(1, 1); }\n}\n",
	}
	cells[ConformanceKey{"size_projections", "java"}] = ConformanceCell{
		Path:     "SizeTest.java",
		Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass SizeTest {\n  @Test void t() { int[] xs = {1, 2}; assertEquals(2, xs.length); }\n}\n",
		Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass SizeTest {\n  @Test void t() { var xs = f(1); assertEquals(2, xs.custom()); }\n}\n",
	}
	cells[ConformanceKey{"message_projections", "java"}] = ConformanceCell{
		Path:     "MsgTest.java",
		Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass MsgTest {\n  @Test void t() { var err = f(1); assertEquals(\"boom\", err.getMessage()); }\n}\n",
		Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass MsgTest {\n  @Test void t() { var err = f(1); assertEquals(\"boom\", err.custom()); }\n}\n",
	}

	cells[ConformanceKey{"regions_and_exits", "kt"}] = ConformanceCell{
		Path:     "RegionsTest.kt",
		Positive: "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass RegionsTest {\n  @Test fun t() { if (flag) { return }; assertEquals(3, f(1)) }\n}\n",
		Control:  "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass RegionsTest {\n  @Test fun t() { assertEquals(3, f(1)) }\n}\n",
	}
	cells[ConformanceKey{"unknowns", "kt"}] = ConformanceCell{
		Path:     "UnkTest.kt",
		Positive: "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass UnkTest {\n  @Test fun t() { mystery(); assertEquals(3, f(1)) }\n}\n",
		Control:  "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass UnkTest {\n  @Test fun t() { assertEquals(1, 1) }\n}\n",
	}
	cells[ConformanceKey{"size_projections", "kt"}] = ConformanceCell{
		Path:     "SizeTest.kt",
		Positive: "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass SizeTest {\n  @Test fun t() { val xs = \"ab\"; assertEquals(2, xs.length) }\n}\n",
		Control:  "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass SizeTest {\n  @Test fun t() { val xs = \"ab\"; assertEquals(2, xs.custom()) }\n}\n",
	}
	cells[ConformanceKey{"message_projections", "kt"}] = ConformanceCell{
		Path:     "MsgTest.kt",
		Positive: "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass MsgTest {\n  @Test fun t() { val err = f(1); assertEquals(\"boom\", err.message) }\n}\n",
		Control:  "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass MsgTest {\n  @Test fun t() { val err = f(1); assertEquals(\"boom\", err.custom()) }\n}\n",
	}

	cells[ConformanceKey{"regions_and_exits", "cs"}] = ConformanceCell{
		Path:     "RegionsTests.cs",
		Positive: "using Xunit;\npublic class RegionsTests {\n  [Fact] public void T() { if (flag) { return; } Assert.Equal(3, f(1)); }\n}\n",
		Control:  "using Xunit;\npublic class RegionsTests {\n  [Fact] public void T() { Assert.Equal(3, f(1)); }\n}\n",
	}
	cells[ConformanceKey{"unknowns", "cs"}] = ConformanceCell{
		Path:     "UnkTests.cs",
		Positive: "using Xunit;\npublic class UnkTests {\n  [Fact] public void T() { mystery(); Assert.Equal(3, f(1)); }\n}\n",
		Control:  "using Xunit;\npublic class UnkTests {\n  [Fact] public void T() { Assert.Equal(1, 1); }\n}\n",
	}
	cells[ConformanceKey{"size_projections", "cs"}] = ConformanceCell{
		Path:          "SizeTests.cs",
		Positive:      "using Xunit;\npublic class SizeTests {\n  [Fact] public void T() { var xs = new int[] { 1, 2 }; Assert.Equal(2, xs.Length); }\n}\n",
		Control:       "using Xunit;\npublic class SizeTests {\n  [Fact] public void T() { var xs = new int[] { 1, 2 }; Assert.Equal(2, xs.Custom()); }\n}\n",
		VerifyControl: verifyProjectionControl("xs.Custom"),
	}
	cells[ConformanceKey{"message_projections", "cs"}] = ConformanceCell{
		Path:          "MsgTests.cs",
		Positive:      "using Xunit;\npublic class MsgTests {\n  [Fact] public void T() { var err = f(1); Assert.Equal(\"boom\", err.Message); }\n}\n",
		Control:       "using Xunit;\npublic class MsgTests {\n  [Fact] public void T() { var err = f(1); Assert.Equal(\"boom\", err.Custom()); }\n}\n",
		VerifyControl: verifyMessageControl("err.Custom", `"boom"`),
	}

	cells[ConformanceKey{"regions_and_exits", "rb"}] = ConformanceCell{
		Path:     "regions_spec.rb",
		Positive: "RSpec.describe 'R' do\n  it 'r' do\n    if flag\n      return\n    end\n    expect(f(1)).to eq 3\n  end\nend\n",
		Control:  "RSpec.describe 'R' do\n  it 'r' do\n    expect(f(1)).to eq 3\n  end\nend\n",
	}
	cells[ConformanceKey{"unknowns", "rb"}] = ConformanceCell{
		Path:     "unk_spec.rb",
		Positive: "RSpec.describe 'U' do\n  it 'u' do\n    mystery()\n    expect(f(1)).to eq 3\n  end\nend\n",
		Control:  "RSpec.describe 'U' do\n  it 'u' do\n    expect(1).to eq 1\n  end\nend\n",
	}
	cells[ConformanceKey{"size_projections", "rb"}] = ConformanceCell{
		Path:     "size_spec.rb",
		Positive: "RSpec.describe 'P' do\n  it 'p' do\n    xs = [1, 2]\n    expect(xs.length).to eq 2\n  end\nend\n",
		Control:  "RSpec.describe 'P' do\n  it 'p' do\n    xs = [1, 2]\n    expect(xs.custom).to eq 2\n  end\nend\n",
	}
	cells[ConformanceKey{"message_projections", "rb"}] = ConformanceCell{
		Path:     "msg_spec.rb",
		Positive: "RSpec.describe 'M' do\n  it 'm' do\n    err = f(1)\n    expect(err.message).to eq \"boom\"\n  end\nend\n",
		Control:  "RSpec.describe 'M' do\n  it 'm' do\n    err = f(1)\n    expect(err.custom).to eq \"boom\"\n  end\nend\n",
	}

	cells[ConformanceKey{"regions_and_exits", "php"}] = ConformanceCell{
		Path:     "RegionsTest.php",
		Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testR(): void { if ($flag) { return; } $this->assertEquals(3, f(1)); }\n}\n",
		Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RegionsTest extends TestCase {\n  public function testR(): void { $this->assertEquals(3, f(1)); }\n}\n",
	}
	cells[ConformanceKey{"unknowns", "php"}] = ConformanceCell{
		Path:     "UnkTest.php",
		Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass UnkTest extends TestCase {\n  public function testU(): void { mystery(); $this->assertEquals(3, f(1)); }\n}\n",
		Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass UnkTest extends TestCase {\n  public function testU(): void { $this->assertEquals(1, 1); }\n}\n",
	}
	cells[ConformanceKey{"size_projections", "php"}] = ConformanceCell{
		Path:          "SizeTest.php",
		Positive:      "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass SizeTest extends TestCase {\n  public function testP(): void { $xs = [1, 2]; $this->assertEquals(2, count($xs)); }\n}\n",
		Control:       "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass SizeTest extends TestCase {\n  public function testP(): void { $xs = [1, 2]; $this->assertEquals(2, custom($xs)); }\n}\n",
		VerifyControl: verifyProjectionControl("custom"),
	}
	cells[ConformanceKey{"message_projections", "php"}] = ConformanceCell{
		Path:          "MsgTest.php",
		Positive:      "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass MsgTest extends TestCase {\n  public function testM(): void { $err = f(1); $this->assertEquals(\"boom\", $err->getMessage()); }\n}\n",
		Control:       "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass MsgTest extends TestCase {\n  public function testM(): void { $err = f(1); $this->assertEquals(\"boom\", $err->custom()); }\n}\n",
		VerifyControl: verifyMessageControl("$err->custom", `"boom"`),
	}

	cells[ConformanceKey{"regions_and_exits", "swift"}] = ConformanceCell{
		Path:     "RegionsTests.swift",
		Positive: "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testR() { if flag { return }; XCTAssertEqual(f(1), 3) }\n}\n",
		Control:  "import XCTest\nfinal class RegionsTests: XCTestCase {\n  func testR() { XCTAssertEqual(f(1), 3) }\n}\n",
	}
	cells[ConformanceKey{"unknowns", "swift"}] = ConformanceCell{
		Path:     "UnkTests.swift",
		Positive: "import XCTest\nfinal class UnkTests: XCTestCase {\n  func testU() { mystery(); XCTAssertEqual(f(1), 3) }\n}\n",
		Control:  "import XCTest\nfinal class UnkTests: XCTestCase {\n  func testU() { XCTAssertEqual(1, 1) }\n}\n",
	}
	cells[ConformanceKey{"size_projections", "swift"}] = ConformanceCell{
		Path:     "SizeTests.swift",
		Positive: "import XCTest\nfinal class SizeTests: XCTestCase {\n  func testP() { let xs = [1, 2]; XCTAssertEqual(xs.count, 2) }\n}\n",
		Control:  "import XCTest\nfinal class SizeTests: XCTestCase {\n  func testP() { let xs = [1, 2]; XCTAssertEqual(xs.custom(), 2) }\n}\n",
	}
	cells[ConformanceKey{"message_projections", "swift"}] = ConformanceCell{
		Path:     "MsgTests.swift",
		Positive: "import XCTest\nfinal class MsgTests: XCTestCase {\n  func testM() { let err = f(1); XCTAssertEqual(err.localizedDescription, \"boom\") }\n}\n",
		Control:  "import XCTest\nfinal class MsgTests: XCTestCase {\n  func testM() { let err = f(1); XCTAssertEqual(err.custom(), \"boom\") }\n}\n",
	}

	cells[ConformanceKey{"regions_and_exits", "cpp"}] = ConformanceCell{
		Path:     "regions_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(RSuite, R) { if (flag) { return; } EXPECT_EQ(f(1), 3); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(RSuite, R) { EXPECT_EQ(f(1), 3); }\n",
	}
	cells[ConformanceKey{"unknowns", "cpp"}] = ConformanceCell{
		Path:     "unk_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(USuite, U) { mystery(); EXPECT_EQ(f(1), 3); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(USuite, U) { EXPECT_EQ(1, 1); }\n",
	}
	cells[ConformanceKey{"size_projections", "cpp"}] = ConformanceCell{
		Path:     "size_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(PSuite, P) { std::string xs = \"ab\"; EXPECT_EQ(xs.size(), 2); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(PSuite, P) { std::string xs = \"ab\"; EXPECT_EQ(xs.custom(), 2); }\n",
	}
	cells[ConformanceKey{"message_projections", "cpp"}] = ConformanceCell{
		Path:     "msg_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(MSuite, M) { auto err = f(1); EXPECT_EQ(err.what(), \"boom\"); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(MSuite, M) { auto err = f(1); EXPECT_EQ(err.custom(), \"boom\"); }\n",
	}
}

func fillUnsupportedConformanceCells(cells map[ConformanceKey]ConformanceCell, conventions *fw.Set) {
	for _, a := range adapterOrder {
		fws := conventions.Frameworks(a.name)
		fwSuffix := "bound frameworks"
		if len(fws) > 0 {
			fwSuffix = strings.Join(fws, ", ")
		}
		hasRootTypes := conventions.HasEntry(a.name, func(e fw.Entry) bool { return len(e.RootTypes) > 0 })
		defaults := map[string]string{
			"expected_failures": func() string {
				if !hasRootTypes {
					return "no root failure types in " + fwSuffix
				}
				return "root failure types not lowered on " + a.name
			}(),
			"settlement":       "no detached execution conventions in " + fwSuffix,
			"snapshots":        "no snapshot conventions in " + fwSuffix,
			"tolerances":       "no tolerance conventions in " + fwSuffix,
			"lenient_marks":    "no lenient mark conventions in " + fwSuffix,
			"ambient_reads":    "no ambient read rows in " + fwSuffix,
			"nullable_lookups": "no nullable lookup contract registered on " + a.name,
		}
		for capID, reason := range defaults {
			key := ConformanceKey{capID, a.name}
			if _, exists := cells[key]; !exists {
				cells[key] = ConformanceCell{Unsupported: reason}
			}
		}
	}
}
