package graph

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// CapabilityInfo describes one shared capability tracked across all registered
// language surfaces.
type CapabilityInfo struct {
	ID          string
	Name        string
	Description string
}

// CapabilityStatus records whether a registered surface supports a shared
// capability. When Supported is false, Reason must be non-empty.
type CapabilityStatus struct {
	Supported bool
	Reason    string
}

func supportedCapability() CapabilityStatus {
	return CapabilityStatus{Supported: true}
}

func unsupportedCapability(reason string) CapabilityStatus {
	return CapabilityStatus{Supported: false, Reason: reason}
}

var sharedCapabilities = []CapabilityInfo{
	{ID: "declarations", Name: "Declarations", Description: "Test declaration discovery and skip state"},
	{ID: "checks", Name: "Checks", Description: "Assertion recognition with operand roles"},
	{ID: "fatality", Name: "Fatality", Description: "Failure paths and fatal vs. non-fatal termination"},
	{ID: "setup_scope", Name: "Setup scope", Description: "Enclosing setup hooks and inherited test setup"},
	{ID: "declared_rows", Name: "Declared rows", Description: "Static parametrized and table-driven row expansion"},
	{ID: "branches_and_loops", Name: "Branches and loops", Description: "Conditional branches, early returns, and loop iteration paths"},
	{ID: "regions_and_exits", Name: "Regions and exits", Description: "Typed Region and Exit lowering for control-flow structure"},
	{ID: "value_flow", Name: "Value flow", Description: "Local bindings, aliases, helper summaries, and value dependencies"},
	{ID: "unknowns", Name: "Unknowns", Description: "First-class Unknown recording preserving uncertainty"},
	{ID: "interactions", Name: "Interactions", Description: "Mock double setup and interaction verification checks"},
	{ID: "receiver_methods", Name: "Receiver methods", Description: "Method resolution on locally constructed project receivers"},
	{ID: "expected_failures", Name: "Expected failures", Description: "Expected-failure regions (block, closure, and attribute forms)"},
	{ID: "settlement", Name: "Settlement", Description: "Detached execution and unsettled checks"},
	{ID: "snapshots", Name: "Snapshots", Description: "Snapshot expectation conventions"},
	{ID: "tolerances", Name: "Tolerances", Description: "Numeric tolerance and delta assertion conventions"},
	{ID: "lenient_marks", Name: "Lenient marks", Description: "Non-strict expected-failure mark conventions"},
	{ID: "ambient_reads", Name: "Ambient reads", Description: "Environment and platform ambient read conventions"},
	{ID: "size_projections", Name: "Size projections", Description: "Demonstrated standard size projection (SizeOf) on a proven receiver (does not certify unmodeled collection constructors or opaque producers)"},
	{ID: "message_projections", Name: "Message projections", Description: "Error and value message projections (MessageOf)"},
	{ID: "nullable_lookups", Name: "Nullable lookups", Description: "Standard nullable lookup contracts (NullableLookup)"},
	{ID: "auto_member_doubles", Name: "Auto-member doubles", Description: "Unconfigured auto-member test double derivation"},
	{ID: "target_patching", Name: "Target patching", Description: "Mock patching or spying on a named production target"},
	{ID: "reversible_projections", Name: "Reversible projections", Description: "Reversible encoding/conversion projection detection"},
	{ID: "universal_quantifiers", Name: "Universal quantifiers", Description: "Universal quantifier (all/every) check lowering"},
	{ID: "membership_probes", Name: "Membership probes", Description: "Loop-iterated membership probe lowering"},
	{ID: "text_boundaries", Name: "Text boundaries", Description: "Prefix and suffix text boundary check lowering"},
}

// Capabilities returns the shared capabilities tracked across every registered
// language surface in canonical order.
func Capabilities() []CapabilityInfo {
	return slices.Clone(sharedCapabilities)
}

// DescribeLanguages formats each registered surface with its extensions,
// bound framework tables, and status for every shared capability.
func DescribeLanguages(conventions *fw.Set) string {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	surfaces := SurfacesWith(conventions)
	caps := Capabilities()
	var b strings.Builder
	fmt.Fprintf(&b, "%d surfaces, %d capabilities\n", len(surfaces), len(caps))
	for _, s := range surfaces {
		exts := make([]string, len(s.Extensions))
		for i, ext := range s.Extensions {
			exts[i] = "." + ext
		}
		fws := conventions.Frameworks(s.Name)
		fwText := "(none)"
		if len(fws) > 0 {
			fwText = strings.Join(fws, ", ")
		}
		fmt.Fprintf(&b, "\n%s (%s)\n", s.DisplayName, s.Name)
		fmt.Fprintf(&b, "  extensions: %s\n", strings.Join(exts, ", "))
		fmt.Fprintf(&b, "  frameworks: %s\n", fwText)
		b.WriteString("  capabilities:\n")
		for _, c := range caps {
			st := s.Capabilities[c.ID]
			if st.Supported {
				fmt.Fprintf(&b, "    %s: supported\n", c.ID)
			} else {
				fmt.Fprintf(&b, "    %s: unsupported (%s)\n", c.ID, st.Reason)
			}
		}
	}
	return b.String()
}

// CapabilityMatrixMarkdown renders the supported-surfaces capability matrix as
// a Markdown table from the registered adapters and framework tables.
func CapabilityMatrixMarkdown(conventions *fw.Set) string {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	surfaces := SurfacesWith(conventions)
	caps := Capabilities()

	headers := make([]string, 0, 3+len(caps))
	headers = append(headers, "Surface", "Extensions", "Frameworks")
	for _, c := range caps {
		headers = append(headers, c.Name)
	}

	var b strings.Builder
	writeRow := func(cols []string) {
		b.WriteString("| ")
		b.WriteString(strings.Join(cols, " | "))
		b.WriteString(" |\n")
	}
	writeRow(headers)
	sep := make([]string, len(headers))
	for i := range sep {
		sep[i] = "---"
	}
	writeRow(sep)

	for _, s := range surfaces {
		exts := make([]string, len(s.Extensions))
		for i, ext := range s.Extensions {
			exts[i] = "`." + ext + "`"
		}
		fws := conventions.Frameworks(s.Name)
		fwCols := make([]string, len(fws))
		for i, name := range fws {
			fwCols[i] = "`" + name + "`"
		}
		fwCell := "—"
		if len(fwCols) > 0 {
			fwCell = strings.Join(fwCols, ", ")
		}

		row := make([]string, 0, len(headers))
		row = append(row,
			fmt.Sprintf("%s (`%s`)", s.DisplayName, s.Name),
			strings.Join(exts, ", "),
			fwCell,
		)
		for _, c := range caps {
			st := s.Capabilities[c.ID]
			if st.Supported {
				row = append(row, "supported")
			} else {
				row = append(row, "unsupported: "+strings.ReplaceAll(st.Reason, "|", "\\|"))
			}
		}
		writeRow(row)
	}
	return b.String()
}

// EvaluateConstructConformance executes every cell for a narrow shared
// construct (such as truncating_loop or parameter_uses) and fails closed if
// any registered surface is missing a fixture or fails its positive/control
// verifiers without an explicit grounded Unsupported reason.
func EvaluateConstructConformance(construct string, conventions *fw.Set) (map[string]CapabilityStatus, error) {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	bySurface, ok := constructConformanceCells()[construct]
	if !ok {
		return nil, fmt.Errorf("unknown construct conformance %q", construct)
	}
	return evaluateConstructCells(construct, bySurface, conventions)
}

func evaluateConstructCells(construct string, bySurface map[string]ConformanceCell, conventions *fw.Set) (map[string]CapabilityStatus, error) {
	res := make(map[string]CapabilityStatus, len(adapterOrder))
	var problems []string
	for _, a := range adapterOrder {
		cell, ok := bySurface[a.name]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s/%s: missing conformance fixture", construct, a.name))
			res[a.name] = supportedCapability()
			continue
		}
		if strings.TrimSpace(cell.Unsupported) != "" {
			res[a.name] = unsupportedCapability(cell.Unsupported)
			continue
		}
		st := EvaluateConformanceCell(construct, cell, conventions)
		if !st.Supported {
			problems = append(problems, fmt.Sprintf("%s/%s: %s", construct, a.name, st.Reason))
			res[a.name] = supportedCapability()
			continue
		}
		res[a.name] = st
	}
	if len(problems) > 0 {
		return res, fmt.Errorf("construct conformance failed: %s", strings.Join(problems, "; "))
	}
	return res, nil
}

// ConstructSupport returns evaluated conformance for a narrow shared construct
// within an existing coarse capability family. Missing or failing fixtures fail
// closed (keeping the surface obligation unresolved) rather than silently
// marking a surface unsupported.
func ConstructSupport(construct string, conventions *fw.Set) map[string]CapabilityStatus {
	if conventions == nil || conventions == fw.Builtin() {
		builtinConstructSupportOnce.Do(func() {
			builtinConstructSupport = computeConstructSupport(fw.Builtin())
		})
		return maps.Clone(builtinConstructSupport[construct])
	}
	return maps.Clone(computeConstructSupport(conventions)[construct])
}

func computeConstructSupport(conventions *fw.Set) map[string]map[string]CapabilityStatus {
	all := constructConformanceCells()
	out := make(map[string]map[string]CapabilityStatus, len(all))
	for construct, bySurface := range all {
		res, _ := evaluateConstructCells(construct, bySurface, conventions)
		out[construct] = res
	}
	return out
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

	// Auto-member doubles and target patching restored via FM06 paired evidence.
	cells[ConformanceKey{"auto_member_doubles", "py"}] = ConformanceCell{
		Path:     "test_auto_double.py",
		Positive: "from unittest.mock import MagicMock\ndef test_auto():\n    m = MagicMock()\n    assert m.total()\n",
		Control:  "from unittest.mock import MagicMock\ndef test_configured():\n    m = MagicMock()\n    m.total.return_value = 3\n    assert m.total() == 3\n",
	}
	cells[ConformanceKey{"auto_member_doubles", "rb"}] = ConformanceCell{
		Path:     "auto_double_spec.rb",
		Positive: "RSpec.describe 'auto' do\n  it 'uses spy' do\n    s = spy('cart')\n    expect(s.total).to be_truthy\n  end\nend\n",
		Control:  "RSpec.describe 'auto' do\n  it 'uses real' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
	}
	cells[ConformanceKey{"target_patching", "py"}] = ConformanceCell{
		Support:  map[string]string{"shop.py": "def price(x):\n    return x * 2\n"},
		Path:     "test_patch.py",
		Positive: "from unittest.mock import patch\nimport shop\ndef test_patched():\n    with patch('shop.price', return_value=10):\n        assert shop.price(5) == 10\n",
		Control:  "from unittest.mock import patch\nimport shop\ndef test_wrapped():\n    with patch('shop.price', wraps=shop.price):\n        assert shop.price(5) == 10\n",
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		cells[ConformanceKey{"target_patching", spec.surface}] = ConformanceCell{
			Support:  map[string]string{"shop." + spec.ext: `export function price(x) { return x * 2; }`},
			Path:     "patch.test." + spec.ext,
			Positive: `import * as shop from "./shop"; test("patch", () => { vi.spyOn(shop, "price").mockReturnValue(10); expect(shop.price(5)).toBe(10); })`,
			Control:  `import * as shop from "./shop"; test("calls through", () => { vi.spyOn(shop, "price"); expect(shop.price(5)).toBe(10); })`,
		}
	}

	// Hook-backed capabilities derived from existing adapter registrations.
	cells[ConformanceKey{"reversible_projections", "go"}] = ConformanceCell{
		Path:     "rev_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestRev(t *testing.T) {\n\tx := \"a\"\n\tif x != string([]byte(x)) { t.Fatal() }\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestRev(t *testing.T) {\n\tx := \"a\"\n\tif x != \"a\" { t.Fatal() }\n}\n",
	}
	cells[ConformanceKey{"reversible_projections", "py"}] = ConformanceCell{
		Path:     "test_rev.py",
		Positive: "def test_rev():\n    x = 'a'\n    assert x == x.encode().decode()\n",
		Control:  "def test_rev():\n    x = 'a'\n    assert x == 'a'\n",
	}
	cells[ConformanceKey{"universal_quantifiers", "go"}] = ConformanceCell{
		Path:     "quant_test.go",
		Positive: "package p\nimport (\n\t\"slices\"\n\t\"testing\"\n)\nfunc TestAll(t *testing.T) {\n\trows := fetch()\n\tif slices.ContainsFunc(rows, func(x int) bool { return x <= 0 }) { t.Fatal() }\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestAll(t *testing.T) {\n\tif f(1) != 3 { t.Fatal() }\n}\n",
	}
	cells[ConformanceKey{"universal_quantifiers", "py"}] = ConformanceCell{
		Path:     "test_quant.py",
		Positive: "def test_all():\n    rows = fetch()\n    assert all(x > 0 for x in rows)\n",
		Control:  "def test_all():\n    assert f(1) == 3\n",
	}
	cells[ConformanceKey{"universal_quantifiers", "rs"}] = ConformanceCell{
		Path:     "quant.rs",
		Positive: "#[test]\nfn check_all() {\n    let rows = fetch();\n    assert!(rows.iter().all(|x| *x > 0));\n}\n",
		Control:  "#[test]\nfn check_all() {\n    assert_eq!(f(1), 3);\n}\n",
	}
	cells[ConformanceKey{"membership_probes", "go"}] = ConformanceCell{
		Support:  map[string]string{"prod.go": "package p\nvar ids = map[string]bool{\"a\": true, \"b\": true}\nfunc selected(k string) bool {\n\t_, ok := ids[k]\n\treturn ok\n}\n"},
		Path:     "probe_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestProbe(t *testing.T) {\n\tfor k := range ids {\n\t\tif !selected(k) { t.Fatal() }\n\t}\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestProbe(t *testing.T) {\n\tif f(1) != 3 { t.Fatal() }\n}\n",
	}
	cells[ConformanceKey{"membership_probes", "py"}] = ConformanceCell{
		Support:  map[string]string{"registry.py": "IDS = [2, 3]\ndef selected(n):\n    return n in IDS\n"},
		Path:     "test_probe.py",
		Positive: "from registry import IDS, selected\ndef test_probe():\n    for k in IDS:\n        assert selected(k)\n",
		Control:  "def test_probe():\n    assert f(1) == 3\n",
	}
	cells[ConformanceKey{"membership_probes", "rs"}] = ConformanceCell{
		Path:     "probe.rs",
		Positive: "const IDS: [i32; 2] = [2, 3];\nfn selected(n: i32) -> bool { IDS.contains(&n) }\n#[test]\nfn probe() {\n    for k in IDS {\n        assert!(selected(k));\n    }\n}\n",
		Control:  "#[test]\nfn probe() {\n    assert_eq!(f(1), 3);\n}\n",
	}
	cells[ConformanceKey{"text_boundaries", "go"}] = ConformanceCell{
		Path:     "bound_test.go",
		Positive: "package p\nimport (\n\t\"strings\"\n\t\"testing\"\n)\nfunc TestBound(t *testing.T) {\n\tif !strings.HasPrefix(f(\"a\"), \"a\") { t.Fatal() }\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestBound(t *testing.T) {\n\tif f(\"a\") != \"a\" { t.Fatal() }\n}\n",
	}
	cells[ConformanceKey{"text_boundaries", "py"}] = ConformanceCell{
		Path:     "test_bound.py",
		Positive: "def test_bound():\n    assert f('a').startswith('a')\n",
		Control:  "def test_bound():\n    assert f('a') == 'a'\n",
	}
	cells[ConformanceKey{"text_boundaries", "rs"}] = ConformanceCell{
		Path:     "bound.rs",
		Positive: "#[test]\nfn bound() {\n    assert!(f(\"a\").starts_with(\"a\"));\n}\n",
		Control:  "#[test]\nfn bound() {\n    assert_eq!(f(\"a\"), \"a\");\n}\n",
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		cells[ConformanceKey{"universal_quantifiers", spec.surface}] = ConformanceCell{
			Path:     "quant.test." + spec.ext,
			Positive: "test(\"all\", () => { const rows = fetch(); expect(rows.every(x => x > 0)).toBe(true); });\n",
			Control:  "test(\"all\", () => { expect(f(1)).toBe(3); });\n",
		}
		cells[ConformanceKey{"membership_probes", spec.surface}] = ConformanceCell{
			Support:  map[string]string{"registry." + spec.ext: "export const ids = [\"x\", \"y\"];\nexport function member(k) { return ids.includes(k); }\n"},
			Path:     "probe.test." + spec.ext,
			Positive: "import { ids, member } from \"./registry." + spec.ext + "\";\ntest(\"probe\", () => { for (const k of ids) { expect(member(k)).toBe(true); } });\n",
			Control:  "test(\"probe\", () => { expect(f(1)).toBe(3); });\n",
		}
		cells[ConformanceKey{"text_boundaries", spec.surface}] = ConformanceCell{
			Path:     "bound.test." + spec.ext,
			Positive: "test(\"bound\", () => { assert(f(\"a\").startsWith(\"a\")); });\n",
			Control:  "test(\"bound\", () => { expect(f(\"a\")).toBe(\"a\"); });\n",
		}
	}

	// Ambient reads across the 12 surfaces registered in ambient.go (swift unsupported).
	cells[ConformanceKey{"ambient_reads", "go"}] = ConformanceCell{
		Path:     "env_test.go",
		Positive: "package p\nimport (\"os\"; \"testing\")\nfunc TestEnv(t *testing.T) { if os.Getenv(\"CI\") == \"\" { return }; if f(1) != 3 { t.Fatal() } }\n",
		Control:  "package p\nimport \"testing\"\nfunc TestEnv(t *testing.T) { if f(1) != 3 { t.Fatal() } }\n",
	}
	cells[ConformanceKey{"ambient_reads", "py"}] = ConformanceCell{
		Path:     "test_env.py",
		Positive: "import os\ndef test_env():\n    if not os.getenv('CI'):\n        return\n    assert f(1) == 3\n",
		Control:  "def test_env():\n    assert f(1) == 3\n",
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		cells[ConformanceKey{"ambient_reads", spec.surface}] = ConformanceCell{
			Path:     "env.test." + spec.ext,
			Positive: "test(\"env\", () => { if (!process.env.CI) { return } expect(f(1)).toBe(3) })\n",
			Control:  "test(\"env\", () => { expect(f(1)).toBe(3) })\n",
		}
	}
	cells[ConformanceKey{"ambient_reads", "rs"}] = ConformanceCell{
		Path:     "env.rs",
		Positive: "#[test]\nfn env_case() { if std::env::var(\"CI\").is_err() { return; } assert_eq!(f(1), 3); }\n",
		Control:  "#[test]\nfn env_case() { assert_eq!(f(1), 3); }\n",
	}
	cells[ConformanceKey{"ambient_reads", "java"}] = ConformanceCell{
		Path:     "EnvTest.java",
		Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass EnvTest {\n  @Test void env() { if (System.getenv(\"CI\") == null) { return; } assertEquals(3, f(1)); }\n}\n",
		Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass EnvTest {\n  @Test void env() { assertEquals(3, f(1)); }\n}\n",
	}
	cells[ConformanceKey{"ambient_reads", "kt"}] = ConformanceCell{
		Path:     "EnvTest.kt",
		Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass EnvTest {\n  @Test fun env() { if (System.getenv(\"CI\") == null) { return }; assertEquals(3, f(1)) }\n}\n",
		Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass EnvTest {\n  @Test fun env() { assertEquals(3, f(1)) }\n}\n",
	}
	cells[ConformanceKey{"ambient_reads", "cs"}] = ConformanceCell{
		Path:     "EnvTests.cs",
		Positive: "using System;\nusing Xunit;\npublic class EnvTests {\n  [Fact] public void Env() { if (Environment.GetEnvironmentVariable(\"CI\") == null) { return; } Assert.Equal(3, f(1)); }\n}\n",
		Control:  "using Xunit;\npublic class EnvTests {\n  [Fact] public void Env() { Assert.Equal(3, f(1)); }\n}\n",
	}
	cells[ConformanceKey{"ambient_reads", "rb"}] = ConformanceCell{
		Path:     "env_spec.rb",
		Positive: "RSpec.describe 'env' do\n  it 'checks' do\n    return unless ENV['CI']\n    expect(f(1)).to eq(3)\n  end\nend\n",
		Control:  "RSpec.describe 'env' do\n  it 'checks' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
	}
	cells[ConformanceKey{"ambient_reads", "php"}] = ConformanceCell{
		Path:     "EnvTest.php",
		Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass EnvTest extends TestCase {\n  public function testEnv(): void { if (!getenv('CI')) { return; } $this->assertEquals(3, f(1)); }\n}\n",
		Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass EnvTest extends TestCase {\n  public function testEnv(): void { $this->assertEquals(3, f(1)); }\n}\n",
	}
	cells[ConformanceKey{"ambient_reads", "cpp"}] = ConformanceCell{
		Path:     "env_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(EnvSuite, Env) { if (!getenv(\"CI\")) { return; } EXPECT_EQ(f(1), 3); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(EnvSuite, Env) { EXPECT_EQ(f(1), 3); }\n",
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
			"settlement":             "no detached execution conventions in " + fwSuffix,
			"snapshots":              "no snapshot conventions in " + fwSuffix,
			"tolerances":             "no tolerance conventions in " + fwSuffix,
			"lenient_marks":          "no lenient mark conventions in " + fwSuffix,
			"ambient_reads":          "no ambient read convention registered on " + a.name,
			"nullable_lookups":       "no nullable lookup contract registered on " + a.name,
			"auto_member_doubles":    "no auto-member double conventions in " + fwSuffix,
			"target_patching":        "no target patching conventions on " + a.name,
			"reversible_projections": "no reversible projection hook registered on " + a.name,
			"universal_quantifiers":  "no universal quantifier hook registered on " + a.name,
			"membership_probes":      "no membership probe hook registered on " + a.name,
			"text_boundaries":        "no text boundary hook registered on " + a.name,
		}
		for capID, reason := range defaults {
			key := ConformanceKey{capID, a.name}
			if _, exists := cells[key]; !exists {
				cells[key] = ConformanceCell{Unsupported: reason}
			}
		}
	}
}

func constructConformanceCells() map[string]map[string]ConformanceCell {
	out := map[string]map[string]ConformanceCell{
		"truncating_loop": {
			"py": {
				Path:     "test_zip.py",
				Positive: "def test_zip():\n    items = fetch()\n    for a, b in zip(items, [1, 2]):\n        assert a == b\n",
				Control:  "def test_zip():\n    items = fetch()\n    for a, b in zip(items, [1, 2], strict=True):\n        assert a == b\n",
			},
		},
		"parameter_uses": {
			"py": {
				Path:     "test_params.py",
				Positive: "import pytest\n@pytest.mark.parametrize('a,b', [(1, 2), (3, 4)])\ndef test_p(a, b):\n    assert f(a) == b\n",
				Control:  "import pytest\n@pytest.mark.parametrize('a,b', [(1, 2), (3, 4)])\ndef test_p(a, b):\n    assert f(1) == b\n",
			},
			"go": {
				Path:     "params_test.go",
				Positive: "package p\nimport \"testing\"\nfunc TestP(t *testing.T) {\n\tfor _, r := range []struct{ name string; input, want int }{{name: \"first\", input: 1, want: 2}, {name: \"second\", input: 3, want: 4}} {\n\t\tt.Run(r.name, func(t *testing.T) {\n\t\t\tif f(r.input) != r.want { t.Fatal() }\n\t\t})\n\t}\n}\n",
				Control:  "package p\nimport \"testing\"\nfunc TestP(t *testing.T) {\n\tfor _, r := range []struct{ name string; input, want int }{{name: \"first\", input: 1, want: 2}, {name: \"second\", input: 3, want: 4}} {\n\t\tt.Run(r.name, func(t *testing.T) {\n\t\t\tif f(1) != r.want { t.Fatal() }\n\t\t})\n\t}\n}\n",
			},
		},
		"handlers": {
			"py": {
				Path:     "test_handler.py",
				Positive: "def test_h():\n    try:\n        f(1)\n    except Exception:\n        assert True\n",
				Control:  "def test_h():\n    assert f(1) == 3\n",
			},
			"java": {
				Path:     "HandlerTest.java",
				Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass HandlerTest {\n  @Test void h() { try { f(1); } catch (Exception e) { assertNotNull(e); } }\n}\n",
				Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass HandlerTest {\n  @Test void h() { assertEquals(3, f(1)); }\n}\n",
			},
			"kt": {
				Path:     "HandlerTest.kt",
				Positive: "import kotlin.test.Test\nimport kotlin.test.assertNotNull\nclass HandlerTest {\n  @Test fun h() { try { f(1) } catch (e: Exception) { assertNotNull(e) } }\n}\n",
				Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass HandlerTest {\n  @Test fun h() { assertEquals(3, f(1)) }\n}\n",
			},
			"cs": {
				Path:     "HandlerTests.cs",
				Positive: "using System;\nusing Xunit;\npublic class HandlerTests {\n  [Fact] public void H() { try { f(1); } catch (Exception e) { Assert.NotNull(e); } }\n}\n",
				Control:  "using Xunit;\npublic class HandlerTests {\n  [Fact] public void H() { Assert.Equal(3, f(1)); }\n}\n",
			},
			"rb": {
				Path:     "handler_spec.rb",
				Positive: "RSpec.describe 'h' do\n  it 'catches' do\n    begin\n      f(1)\n    rescue => e\n      expect(e).not_to be_nil\n    end\n  end\nend\n",
				Control:  "RSpec.describe 'h' do\n  it 'checks' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
			},
			"php": {
				Path:     "HandlerTest.php",
				Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass HandlerTest extends TestCase {\n  public function testH(): void { try { f(1); } catch (\\Exception $e) { $this->assertNotNull($e); } }\n}\n",
				Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass HandlerTest extends TestCase {\n  public function testH(): void { $this->assertEquals(3, f(1)); }\n}\n",
			},
			"swift": {
				Path:     "HandlerTests.swift",
				Positive: "import XCTest\nfinal class HandlerTests: XCTestCase {\n  func testH() { do { try f(1) } catch { XCTAssertNotNil(error) } }\n}\n",
				Control:  "import XCTest\nfinal class HandlerTests: XCTestCase {\n  func testH() { XCTAssertEqual(f(1), 3) }\n}\n",
			},
			"cpp": {
				Path:     "handler_test.cc",
				Positive: "#include <gtest/gtest.h>\nTEST(HSuite, H) { try { f(1); } catch (...) { EXPECT_TRUE(true); } }\n",
				Control:  "#include <gtest/gtest.h>\nTEST(HSuite, H) { EXPECT_EQ(f(1), 3); }\n",
			},
		},
		"sequence_literals": {
			"py": {
				Path:     "test_seq.py",
				Positive: "def test_s():\n    assert f([1, 2]) == [1, 2]\n",
				Control:  "def test_s():\n    assert f(1) == 2\n",
			},
			"go": {
				Path:     "seq_test.go",
				Positive: "package p\nimport \"testing\"\nfunc TestS(t *testing.T) { xs := []int{1, 2}; if len(xs) != 2 { t.Fatal() } }\n",
				Control:  "package p\nimport \"testing\"\nfunc TestS(t *testing.T) { if f(1) != 2 { t.Fatal() } }\n",
			},
			"rs": {
				Path:     "seq.rs",
				Positive: "#[test]\nfn seq() { let xs = [1, 2]; assert_eq!(xs.len(), 2); }\n",
				Control:  "#[test]\nfn seq() { assert_eq!(f(1), 2); }\n",
			},
			"rb": {
				Path:     "seq_spec.rb",
				Positive: "RSpec.describe 's' do\n  it 'checks' do\n    xs = [1, 2]\n    expect(xs.length).to eq(2)\n  end\nend\n",
				Control:  "RSpec.describe 's' do\n  it 'checks' do\n    expect(f(1)).to eq(2)\n  end\nend\n",
			},
		},
		"normalized_equality": {
			"py": {
				Path:     "test_norm.py",
				Positive: "def test_n():\n    assert set(f()) == {1, 2}\n",
				Control:  "def set(x):\n    return x\ndef test_n():\n    assert set(f()) == {1, 2}\n",
			},
		},
		"typed_observations": {
			"php": {
				Path:     "TypesTest.php",
				Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TypesTest extends TestCase {\n  public function testT(): void { $p = f(1); $this->assertIsString($p); }\n}\n",
				Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TypesTest extends TestCase {\n  public function testT(): void { $p = f(1); $this->assertEquals('ok', $p); }\n}\n",
			},
		},
		"configured_doubles": {
			"py": {
				Path:     "test_cfg.py",
				Positive: "from unittest.mock import MagicMock\ndef test_c():\n    m = MagicMock()\n    m.fetch.return_value = 3\n    assert m.fetch() == 3\n",
				Control:  "def test_c():\n    assert f(1) == 3\n",
			},
		},
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		out["parameter_uses"][spec.surface] = ConformanceCell{
			Path:     "params.test." + spec.ext,
			Positive: "test.each([[1, 2], [3, 4]])(\"row\", (a, b) => { expect(f(a)).toBe(b) })\n",
			Control:  "test.each([[1, 2], [3, 4]])(\"row\", (a, b) => { expect(f(1)).toBe(b) })\n",
		}
		out["handlers"][spec.surface] = ConformanceCell{
			Path:     "handler.test." + spec.ext,
			Positive: "test(\"h\", () => { try { f(1) } catch (e) { expect(e).toBeDefined() } })\n",
			Control:  "test(\"h\", () => { expect(f(1)).toBe(3) })\n",
		}
		out["sequence_literals"][spec.surface] = ConformanceCell{
			Path:     "seq.test." + spec.ext,
			Positive: "test(\"s\", () => { const xs = [1, 2]; expect(xs.length).toBe(2) })\n",
			Control:  "test(\"s\", () => { expect(f(1)).toBe(2) })\n",
		}
		out["typed_observations"][spec.surface] = ConformanceCell{
			Path:     "types.test." + spec.ext,
			Positive: "test(\"t\", () => { const p = f(1); expect(typeof p).toBe(\"string\") })\n",
			Control:  "test(\"t\", () => { const p = f(1); expect(p).toBe(\"ok\") })\n",
		}
		out["configured_doubles"][spec.surface] = ConformanceCell{
			Path:     "cfg.test." + spec.ext,
			Positive: "test(\"c\", () => { const m = vi.fn().mockReturnValue(3); expect(m()).toBe(3) })\n",
			Control:  "test(\"c\", () => { expect(f(1)).toBe(3) })\n",
		}
	}
	for _, a := range adapterOrder {
		if _, ok := out["truncating_loop"][a.name]; !ok {
			out["truncating_loop"][a.name] = ConformanceCell{Unsupported: "truncating zip loop lowering is Python-only"}
		}
		if _, ok := out["parameter_uses"][a.name]; !ok {
			reason := "parameter use tracking in parameters.go currently covers py, go, js, ts, tsx only"
			if a.name == "rs" {
				reason = "standard #[test] functions have no built-in parametrized row attribute"
			}
			out["parameter_uses"][a.name] = ConformanceCell{Unsupported: reason}
		}
		if _, ok := out["handlers"][a.name]; !ok {
			out["handlers"][a.name] = ConformanceCell{Unsupported: "no try/catch exception handler syntax on " + a.name}
		}
		if _, ok := out["sequence_literals"][a.name]; !ok {
			out["sequence_literals"][a.name] = ConformanceCell{Unsupported: "sequence literal lowering in sequence.go currently covers py, go, rs, js, ts, tsx, rb only"}
		}
		if _, ok := out["normalized_equality"][a.name]; !ok {
			out["normalized_equality"][a.name] = ConformanceCell{Unsupported: "builtin set/frozenset/sorted normalization is registered on py only (JS/TS/TSX new Set lowers as Kind=new without StdCollection)"}
		}
		if _, ok := out["typed_observations"][a.name]; !ok {
			out["typed_observations"][a.name] = ConformanceCell{Unsupported: "typed assertion lowering currently covers js, ts, tsx, php only"}
		}
		if _, ok := out["configured_doubles"][a.name]; !ok {
			out["configured_doubles"][a.name] = ConformanceCell{Unsupported: "mock return-value configuration lowering currently covers py, js, ts, tsx only"}
		}
	}
	addWildcardAndBlockConstructCells(out)
	return out
}
