package graph

import (
	"maps"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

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
			for _, op := range x.Operations {
				if op.PatchTarget != "" {
					return true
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
					if v.Kind == "call" && !v.MemberCall && len(v.Args) == 1 && v.StdKind == StdCollection &&
						(v.Name == "set" || v.Name == "frozenset" || v.Name == "sorted") {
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
}

func webCapabilityCells(surface, ext string) map[ConformanceKey]ConformanceCell {
	p := func(stem string) string { return stem + ".test." + ext }
	jsxDecl := `test("works", () => { expect(f(1)).toBe(3) })`
	jsxSkip := `test.skip("works", () => { expect(f(1)).toBe(3) })`
	if surface == "tsx" {
		jsxDecl = `test("works", () => { const el = <div />; expect(f(el)).toBe(3) })`
		jsxSkip = `test.skip("works", () => { const el = <div />; expect(f(el)).toBe(3) })`
	}
	return map[ConformanceKey]ConformanceCell{
		{"declarations", surface}: {
			Path:     p("decl"),
			Positive: jsxDecl,
			Control:  jsxSkip,
		},
		{"checks", surface}: {
			Path:     p("check"),
			Positive: `test("check", () => { expect(f(1)).toBe(3) })`,
			Control:  `test("check", () => { checkEqual(f(1), 3) })`,
		},
		{"fatality", surface}: {
			Path:     p("fatal"),
			Positive: `test("fatal", () => { assert.fail(); expect(f(1)).toBe(3) })`,
			Control:  `test("fatal", () => { if (false) { assert.fail() } expect(f(1)).toBe(3) })`,
		},
		{"setup_scope", surface}: {
			Path: p("setup"),
			Positive: `describe("suite", () => {
  let got
  beforeEach(() => { got = f(1) })
  test("reads setup", () => { expect(got).toBe(3) })
})`,
			Control: `describe("suite", () => {
  let got
  beforeEach(() => { got = 3 })
  test("reads setup", () => { expect(got).toBe(3) })
})`,
		},
		{"declared_rows", surface}: {
			Path:     p("rows"),
			Positive: `test.each([[1, 2], [3, 4]])("row", (a, b) => { expect(f(a)).toBe(b) })`,
			Control:  `test("row", () => { expect(f(1)).toBe(2) })`,
		},
		{"branches_and_loops", surface}: {
			Path:     p("loop"),
			Positive: `test("loop", () => { const rows = fetch(); for (const row of rows) { expect(row).toBeTruthy() } })`,
			Control:  `test("loop", () => { const rows = fetch(); expect(rows.length).toBeGreaterThan(0); for (const row of rows) { expect(row).toBeTruthy() } })`,
		},
		{"value_flow", surface}: {
			Path:     p("flow"),
			Positive: `test("flow", () => { const x = f(1); let y = g(x); expect(y).toBe(3) })`,
			Control:  `test("flow", () => { const x = f(1); let y = g(x); y = 3; expect(y).toBe(3) })`,
		},
		{"interactions", surface}: {
			Path:     p("interact"),
			Positive: `test("mock", () => { const m = vi.fn().mockReturnValue(3); m(); expect(m).toHaveBeenCalledOnce() })`,
			Control:  `test("mock", () => { const m = vi.fn().mockReturnValue(3); expect(m()).toBe(3) })`,
		},
	}
}

func ConformanceFixtures(conventions *fw.Set) map[ConformanceKey]ConformanceCell {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	cells := map[ConformanceKey]ConformanceCell{
		// Go
		{"declarations", "go"}: {
			Path:     "decl_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestWorks(t *testing.T) { if f(1) != 3 { t.Fatal() } }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestWorks(t *testing.T) { t.Skip(); if f(1) != 3 { t.Fatal() } }\n",
		},
		{"checks", "go"}: {
			Path:     "check_test.go",
			Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestCheck(t *testing.T) { assert.Equal(t, 3, f(1)) }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestCheck(t *testing.T) { checkEqual(t, 3, f(1)) }\n",
		},
		{"fatality", "go"}: {
			Path:     "fatal_test.go",
			Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestFatal(t *testing.T) { t.Fatal(); assert.Equal(t, 3, f(1)) }\n",
			Control:  "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestFatal(t *testing.T) { t.Error(); assert.Equal(t, 3, f(1)) }\n",
		},
		{"setup_scope", "go"}: {
			Path:     "setup_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestSetup(t *testing.T) {\n\tgot := f(1)\n\tt.Run(\"sub\", func(t *testing.T) { if got != 3 { t.Fatal() } })\n}\n",
			Control:  "package p\nimport \"testing\"\nfunc TestSetup(t *testing.T) {\n\tgot := 3\n\tt.Run(\"sub\", func(t *testing.T) { if got != 3 { t.Fatal() } })\n}\n",
		},
		{"declared_rows", "go"}: {
			Path: "rows_test.go",
			Positive: `package p
import "testing"
func TestRows(t *testing.T) {
	cases := []struct{ name string; in, want int }{
		{name: "a", in: 1, want: 2},
		{name: "b", in: 3, want: 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if f(tc.in) != tc.want { t.Fatal() }
		})
	}
}
`,
			Control: `package p
import "testing"
func TestRows(t *testing.T) {
	if f(1) != 2 { t.Fatal() }
}
`,
		},
		{"branches_and_loops", "go"}: {
			Path:     "loop_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestLoop(t *testing.T) { rows := fetch(); for _, row := range rows { if row == nil { t.Fatal() } } }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestLoop(t *testing.T) { rows := fetch(); if len(rows) == 0 { t.Fatal() }; for _, row := range rows { if row == nil { t.Fatal() } } }\n",
		},
		{"value_flow", "go"}: {
			Path:     "flow_test.go",
			Positive: "package p\nimport \"testing\"\nfunc TestFlow(t *testing.T) { x := f(1); y := g(x); if y != 3 { t.Fatal() } }\n",
			Control:  "package p\nimport \"testing\"\nfunc TestFlow(t *testing.T) { x := f(1); y := g(x); y = 3; if y != 3 { t.Fatal() } }\n",
		},
		{"interactions", "go"}: {
			Unsupported: "no built-in Go mock framework table",
		},

		// Python
		{"declarations", "py"}: {
			Path:     "test_decl.py",
			Positive: "def test_works():\n    assert f(1) == 3\n",
			Control:  "import pytest\n\n@pytest.mark.skip\ndef test_works():\n    assert f(1) == 3\n",
		},
		{"checks", "py"}: {
			Path:          "test_check.py",
			Positive:      "def test_check(self):\n    self.assertEqual(f(1), 3)\n",
			Control:       "def test_check(self):\n    check_equal(f(1), 3)\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "py"}: {
			Path:     "test_fatal.py",
			Positive: "def test_fatal():\n    assert False\n    assert f(1) == 3\n",
			Control:  "def test_fatal():\n    if False:\n        assert False\n    assert f(1) == 3\n",
		},
		{"setup_scope", "py"}: {
			Path: "test_setup.py",
			Positive: `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = f(1)

    def test_reads(self):
        self.assertEqual(self.x, 3)
`,
			Control: `import unittest

class MyTest(unittest.TestCase):
    def setUp(self):
        self.x = 3

    def test_reads(self):
        self.assertEqual(self.x, 3)
`,
		},
		{"declared_rows", "py"}: {
			Path:     "test_rows.py",
			Positive: "import pytest\n\n@pytest.mark.parametrize('a,b', [(1, 2), (3, 4)])\ndef test_rows(a, b):\n    assert f(a) == b\n",
			Control:  "def test_rows():\n    assert f(1) == 2\n",
		},
		{"branches_and_loops", "py"}: {
			Path:     "test_loop.py",
			Positive: "def test_loop():\n    for row in fetch():\n        assert row\n",
			Control:  "def test_loop():\n    rows = fetch()\n    assert rows\n    for row in rows:\n        assert row\n",
		},
		{"value_flow", "py"}: {
			Path:     "test_flow.py",
			Positive: "def test_flow():\n    x = f(1)\n    y = g(x)\n    assert y == 3\n",
			Control:  "def test_flow():\n    x = f(1)\n    y = g(x)\n    y = 3\n    assert y == 3\n",
		},
		{"interactions", "py"}: {
			Path:     "test_interact.py",
			Positive: "def test_mock():\n    m = Mock(return_value=3)\n    m()\n    m.assert_called_once()\n",
			Control:  "def test_mock():\n    m = Mock(return_value=3)\n    assert m() == 3\n",
		},

		// Rust
		{"declarations", "rs"}: {
			Path:     "decl.rs",
			Positive: "#[test]\nfn works() { assert_eq!(f(1), 3); }\n",
			Control:  "#[test]\n#[ignore]\nfn works() { assert_eq!(f(1), 3); }\n",
		},
		{"checks", "rs"}: {
			Path:          "check.rs",
			Positive:      "#[test]\nfn check() { assert_eq!(f(1), 3); }\n",
			Control:       "#[test]\nfn check() { check_equal(f(1), 3); }\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "rs"}: {
			Path:     "fatal.rs",
			Positive: "#[test]\nfn fatal() { panic!(\"stop\"); assert_eq!(f(1), 3); }\n",
			Control:  "#[test]\nfn fatal() { if false { panic!(\"stop\"); } assert_eq!(f(1), 3); }\n",
		},
		{"setup_scope", "rs"}: {
			Unsupported: "standard #[test] functions have no built-in setup hook",
		},
		{"declared_rows", "rs"}: {
			Unsupported: "standard #[test] functions have no built-in parametrized row attribute",
		},
		{"branches_and_loops", "rs"}: {
			Path:     "loop.rs",
			Positive: "#[test]\nfn rows() { let rows = fetch(); for row in rows { assert!(row.valid()); } }\n",
			Control:  "#[test]\nfn rows() { let rows = fetch(); assert_ne!(rows.len(), 0); for row in rows { assert!(row.valid()); } }\n",
		},
		{"value_flow", "rs"}: {
			Path:     "flow.rs",
			Positive: "#[test]\nfn flow() { let x = f(1); let y = g(x); assert_eq!(y, 3); }\n",
			Control:  "#[test]\nfn flow() { let x = f(1); let mut y = g(x); y = 3; assert_eq!(y, 3); }\n",
		},
		{"interactions", "rs"}: {
			Unsupported: "no built-in Rust mock double setup",
		},
		{"declarations", "java"}: {
			Path:     "DeclTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass DeclTest {\n  @Test void works() { assertEquals(3, f(1)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Disabled;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass DeclTest {\n  @Disabled @Test void works() { assertEquals(3, f(1)); }\n}\n",
		},
		{"checks", "java"}: {
			Path:     "CheckTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass CheckTest {\n  @Test void check() { assertEquals(3, f(1)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nclass CheckTest {\n  @Test void check() { checkEqual(3, f(1)); }\n}\n",
		},
		{"fatality", "java"}: {
			Path:     "FatalTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass FatalTest {\n  @Test void fatal() { fail(\"stop\"); assertEquals(3, f(1)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass FatalTest {\n  @Test void fatal() { if (false) { fail(\"stop\"); } assertEquals(3, f(1)); }\n}\n",
		},
		{"setup_scope", "java"}: {
			Path:     "SetupTest.java",
			Positive: "import org.junit.jupiter.api.BeforeEach;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass SetupTest {\n  int val;\n  @BeforeEach void setUp() { this.val = f(1); }\n  @Test void readsSetup() { assertEquals(3, this.val); }\n}\n",
			Control:  "import org.junit.jupiter.api.BeforeEach;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass SetupTest {\n  int val;\n  @BeforeEach void setUp() { this.val = 3; }\n  @Test void readsSetup() { assertEquals(3, this.val); }\n}\n",
		},
		{"declared_rows", "java"}: {
			Path:     "RowsTest.java",
			Positive: "import org.junit.jupiter.params.ParameterizedTest;\nimport org.junit.jupiter.params.provider.CsvSource;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RowsTest {\n  @ParameterizedTest\n  @CsvSource({\"1, 2\", \"2, 4\"})\n  void rows(int input, int want) { assertEquals(want, f(input)); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass RowsTest {\n  @Test void single() { assertEquals(2, f(1)); }\n}\n",
		},
		{"branches_and_loops", "java"}: {
			Path:     "LoopTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertNotNull;\nclass LoopTest {\n  @Test void rows() { var rows = fetch(); for (var row : rows) { assertNotNull(row); } }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass LoopTest {\n  @Test void rows() { var rows = fetch(); assertTrue(rows.size() > 0); for (var row : rows) { assertNotNull(row); } }\n}\n",
		},
		{"value_flow", "java"}: {
			Path:     "FlowTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass FlowTest {\n  @Test void flow() { int x = f(1); int y = g(x); assertEquals(3, y); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.assertEquals;\nclass FlowTest {\n  @Test void flow() { int x = f(1); int y = g(x); y = 3; assertEquals(3, y); }\n}\n",
		},
		{"interactions", "java"}: {
			Path:     "MockTest.java",
			Positive: "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.verify;\nclass MockTest {\n  @Test void interacts() { svc.run(); verify(svc).run(); }\n}\n",
			Control:  "import org.junit.jupiter.api.Test;\nclass MockTest {\n  @Test void interacts() { svc.run(); }\n}\n",
		},
		{"declarations", "kt"}: {
			Path:     "DeclTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass DeclTest {\n  @Test fun `works well`() { assertEquals(3, f(1)) }\n}\n",
			Control:  "import kotlin.test.Ignore\nimport kotlin.test.Test\nimport kotlin.test.assertEquals\nclass DeclTest {\n  @Ignore @Test fun `works well`() { assertEquals(3, f(1)) }\n}\n",
		},
		{"checks", "kt"}: {
			Path:     "CheckTest.kt",
			Positive: "import io.kotest.core.spec.style.StringSpec\nimport io.kotest.matchers.shouldBe\nclass CheckSpec : StringSpec({\n  \"check\" { f(1) shouldBe 3 }\n})\n",
			Control:  "import io.kotest.core.spec.style.StringSpec\nclass CheckSpec : StringSpec({\n  \"check\" { checkEqual(f(1), 3) }\n})\n",
		},
		{"fatality", "kt"}: {
			Path:     "FatalTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nimport kotlin.test.fail\nclass FatalTest {\n  @Test fun fatal() { fail(\"stop\"); assertEquals(3, f(1)) }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nimport kotlin.test.fail\nclass FatalTest {\n  @Test fun fatal() { if (false) { fail(\"stop\") }; assertEquals(3, f(1)) }\n}\n",
		},
		{"setup_scope", "kt"}: {
			Path:     "SetupTest.kt",
			Positive: "import org.junit.jupiter.api.BeforeEach\nimport org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass SetupTest {\n  var v: Int = 0\n  @BeforeEach fun setUp() { this.v = f(1) }\n  @Test fun readsSetup() { assertEquals(3, this.v) }\n}\n",
			Control:  "import org.junit.jupiter.api.BeforeEach\nimport org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass SetupTest {\n  var v: Int = 0\n  @BeforeEach fun setUp() { this.v = 3 }\n  @Test fun readsSetup() { assertEquals(3, this.v) }\n}\n",
		},
		{"declared_rows", "kt"}: {
			Path:     "RowsTest.kt",
			Positive: "import org.junit.jupiter.params.ParameterizedTest\nimport org.junit.jupiter.params.provider.CsvSource\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass RowsTest {\n  @ParameterizedTest\n  @CsvSource(\"1, 2\", \"2, 4\")\n  fun rows(input: Int, want: Int) { assertEquals(want, f(input)) }\n}\n",
			Control:  "import org.junit.jupiter.api.Test\nimport org.junit.jupiter.api.Assertions.assertEquals\nclass RowsTest {\n  @Test fun single() { assertEquals(2, f(1)) }\n}\n",
		},
		{"branches_and_loops", "kt"}: {
			Path:     "LoopTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertNotNull\nclass LoopTest {\n  @Test fun rows() { val rows = fetch(); for (row in rows) { assertNotNull(row) } }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertNotNull\nimport kotlin.test.assertTrue\nclass LoopTest {\n  @Test fun rows() { val rows = fetch(); assertTrue(rows.size > 0); for (row in rows) { assertNotNull(row) } }\n}\n",
		},
		{"value_flow", "kt"}: {
			Path:     "FlowTest.kt",
			Positive: "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass FlowTest {\n  @Test fun flow() { val x = f(1); var y = g(x); assertEquals(3, y) }\n}\n",
			Control:  "import kotlin.test.Test\nimport kotlin.test.assertEquals\nclass FlowTest {\n  @Test fun flow() { val x = f(1); var y = g(x); y = 3; assertEquals(3, y) }\n}\n",
		},
		{"interactions", "kt"}: {
			Path:     "MockTest.kt",
			Positive: "import org.junit.jupiter.api.Test\nimport org.mockito.Mockito.verify\nclass MockTest {\n  @Test fun interacts() { svc.run(); verify(svc).run() }\n}\n",
			Control:  "import org.junit.jupiter.api.Test\nclass MockTest {\n  @Test fun interacts() { svc.run() }\n}\n",
		},

		// C#
		{"declarations", "cs"}: {
			Path:     "DeclTests.cs",
			Positive: "using Xunit;\npublic class DeclTests {\n  [Fact] public void Works() { Assert.Equal(3, f(1)); }\n}\n",
			Control:  "using Xunit;\npublic class DeclTests {\n  [Fact(Skip = \"wip\")] public void Works() { Assert.Equal(3, f(1)); }\n}\n",
		},
		{"checks", "cs"}: {
			Path:          "CheckTests.cs",
			Positive:      "using Xunit;\npublic class CheckTests {\n  [Fact] public void Check() { Assert.Equal(3, f(1)); }\n}\n",
			Control:       "using Xunit;\npublic class CheckTests {\n  [Fact] public void Check() { CheckEqual(3, f(1)); }\n}\n",
			VerifyControl: verifyCheckControl("CheckEqual"),
		},
		{"fatality", "cs"}: {
			Path:     "FatalTests.cs",
			Positive: "using Xunit;\npublic class FatalTests {\n  [Fact] public void Fatal() { Assert.Fail(\"stop\"); Assert.Equal(3, f(1)); }\n}\n",
			Control:  "using Xunit;\npublic class FatalTests {\n  [Fact] public void Fatal() { if (false) { Assert.Fail(\"stop\"); } Assert.Equal(3, f(1)); }\n}\n",
		},
		{"setup_scope", "cs"}: {
			Path:     "SetupTests.cs",
			Positive: "using Xunit;\npublic class SetupTests {\n  private int _x;\n  public SetupTests() { _x = f(1); }\n  [Fact] public void Reads() { Assert.Equal(3, _x); }\n}\n",
			Control:  "using Xunit;\npublic class SetupTests {\n  private int _x;\n  public SetupTests() { _x = 3; }\n  [Fact] public void Reads() { Assert.Equal(3, _x); }\n}\n",
		},
		{"declared_rows", "cs"}: {
			Path:     "RowsTests.cs",
			Positive: "using Xunit;\npublic class RowsTests {\n  [Theory]\n  [InlineData(1, 2)]\n  [InlineData(3, 4)]\n  public void Row(int a, int b) { Assert.Equal(b, f(a)); }\n}\n",
			Control:  "using Xunit;\npublic class RowsTests {\n  [Fact] public void Row() { Assert.Equal(2, f(1)); }\n}\n",
		},
		{"branches_and_loops", "cs"}: {
			Path:     "LoopTests.cs",
			Positive: "using Xunit;\npublic class LoopTests {\n  [Fact] public void Loop() { var rows = fetch(); foreach (var row in rows) { Assert.NotNull(row); } }\n}\n",
			Control:  "using Xunit;\npublic class LoopTests {\n  [Fact] public void Loop() { var rows = fetch(); Assert.True(rows.Length > 0); foreach (var row in rows) { Assert.NotNull(row); } }\n}\n",
		},
		{"value_flow", "cs"}: {
			Path:     "FlowTests.cs",
			Positive: "using Xunit;\npublic class FlowTests {\n  [Fact] public void Flow() { var x = f(1); var y = g(x); Assert.Equal(3, y); }\n}\n",
			Control:  "using Xunit;\npublic class FlowTests {\n  [Fact] public void Flow() { var x = f(1); var y = g(x); y = 3; Assert.Equal(3, y); }\n}\n",
		},
		{"interactions", "cs"}: {
			Path:     "InteractTests.cs",
			Positive: "using Xunit;\nusing Moq;\npublic class InteractTests {\n  [Fact] public void Mock() { m.Verify(x => x.Run(), Times.Once); }\n}\n",
			Control:  "using Xunit;\npublic class InteractTests {\n  [Fact] public void Mock() { Assert.Equal(3, m.Run()); }\n}\n",
		},
		{"declarations", "rb"}: {
			Path:     "decl_spec.rb",
			Positive: "RSpec.describe 'decl' do\n  it 'works' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'decl' do\n  xit 'works' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
		},
		{"checks", "rb"}: {
			Path:          "check_spec.rb",
			Positive:      "RSpec.describe 'check' do\n  it 'checks' do\n    expect(f(1)).to eq(3)\n  end\nend\n",
			Control:       "RSpec.describe 'check' do\n  it 'checks' do\n    check_equal(f(1), 3)\n  end\nend\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "rb"}: {
			Path:     "fatal_test.rb",
			Positive: "require 'minitest/autorun'\nclass FatalTest < Minitest::Test\n  def test_fatal\n    flunk 'stop'\n    assert_equal 3, f(1)\n  end\nend\n",
			Control:  "require 'minitest/autorun'\nclass FatalTest < Minitest::Test\n  def test_fatal\n    flunk 'stop' if false\n    assert_equal 3, f(1)\n  end\nend\n",
		},
		{"setup_scope", "rb"}: {
			Path:     "setup_spec.rb",
			Positive: "RSpec.describe 'setup' do\n  let(:val) { f(1) }\n  it 'reads let' do\n    expect(val).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'setup' do\n  let(:val) { 3 }\n  it 'reads let' do\n    expect(val).to eq(3)\n  end\nend\n",
		},
		{"declared_rows", "rb"}: {
			Path:     "rows_spec.rb",
			Positive: "RSpec.describe 'rows' do\n  [[1, 2], [3, 4]].each do |input, want|\n    it 'checks row' do\n      expect(f(input)).to eq(want)\n    end\n  end\nend\n",
			Control:  "RSpec.describe 'rows' do\n  it 'single' do\n    expect(f(1)).to eq(2)\n  end\nend\n",
		},
		{"branches_and_loops", "rb"}: {
			Path:     "loop_spec.rb",
			Positive: "RSpec.describe 'loop' do\n  it 'iterates' do\n    rows = fetch()\n    rows.each do |row|\n      expect(row).to be_truthy\n    end\n  end\nend\n",
			Control:  "RSpec.describe 'loop' do\n  it 'iterates' do\n    rows = fetch()\n    expect(rows.length).to be > 0\n    rows.each do |row|\n      expect(row).to be_truthy\n    end\n  end\nend\n",
		},
		{"value_flow", "rb"}: {
			Path:     "flow_spec.rb",
			Positive: "RSpec.describe 'flow' do\n  it 'flows' do\n    x = f(1)\n    y = g(x)\n    expect(y).to eq(3)\n  end\nend\n",
			Control:  "RSpec.describe 'flow' do\n  it 'flows' do\n    x = f(1)\n    y = g(x)\n    y = 3\n    expect(y).to eq(3)\n  end\nend\n",
		},
		{"interactions", "rb"}: {
			Path:     "mock_spec.rb",
			Positive: "RSpec.describe 'mock' do\n  it 'interacts' do\n    expect(svc).to receive(:run)\n    svc.run\n  end\nend\n",
			Control:  "RSpec.describe 'mock' do\n  it 'interacts' do\n    svc.run\n  end\nend\n",
		},
		{"declarations", "php"}: {
			Path:     "DeclTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass DeclTest extends TestCase {\n  public function testWorks(): void { $this->assertEquals(3, f(1)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass DeclTest extends TestCase {\n  public function testWorks(): void { $this->markTestSkipped('skip'); $this->assertEquals(3, f(1)); }\n}\n",
		},
		{"checks", "php"}: {
			Path:     "CheckTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CheckTest extends TestCase {\n  public function testCheck(): void { $this->assertEquals(3, f(1)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CheckTest extends TestCase {\n  public function testCheck(): void { checkEqual(3, f(1)); }\n}\n",
		},
		{"fatality", "php"}: {
			Path:     "FatalTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FatalTest extends TestCase {\n  public function testFatal(): void { $this->fail('stop'); $this->assertEquals(3, f(1)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FatalTest extends TestCase {\n  public function testFatal(): void { if (false) { $this->fail('stop'); } $this->assertEquals(3, f(1)); }\n}\n",
		},
		{"setup_scope", "php"}: {
			Path:     "SetupTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass SetupTest extends TestCase {\n  private $val;\n  protected function setUp(): void { $this->val = f(1); }\n  public function testReadsSetup(): void { $this->assertEquals(3, $this->val); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass SetupTest extends TestCase {\n  private $val;\n  protected function setUp(): void { $this->val = 3; }\n  public function testReadsSetup(): void { $this->assertEquals(3, $this->val); }\n}\n",
		},
		{"declared_rows", "php"}: {
			Path:     "RowsTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nuse PHPUnit\\Framework\\Attributes\\TestWith;\nclass RowsTest extends TestCase {\n  #[TestWith([1, 2])]\n  #[TestWith([2, 4])]\n  public function testRows(int $input, int $want): void { $this->assertEquals($want, f($input)); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass RowsTest extends TestCase {\n  public function testSingle(): void { $this->assertEquals(2, f(1)); }\n}\n",
		},
		{"branches_and_loops", "php"}: {
			Path:     "LoopTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass LoopTest extends TestCase {\n  public function testRows(): void { $rows = fetch(); foreach ($rows as $row) { $this->assertNotNull($row); } }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass LoopTest extends TestCase {\n  public function testRows(): void { $rows = fetch(); $this->assertTrue(count($rows) > 0); foreach ($rows as $row) { $this->assertNotNull($row); } }\n}\n",
		},
		{"value_flow", "php"}: {
			Path:     "FlowTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FlowTest extends TestCase {\n  public function testFlow(): void { $x = f(1); $y = g($x); $this->assertEquals(3, $y); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass FlowTest extends TestCase {\n  public function testFlow(): void { $x = f(1); $y = g($x); $y = 3; $this->assertEquals(3, $y); }\n}\n",
		},
		{"interactions", "php"}: {
			Path:     "MockTest.php",
			Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass MockTest extends TestCase {\n  public function testInteracts(): void { $mock = $this->createMock(Svc::class); $mock->expects($this->once())->method('run'); $mock->run(); }\n}\n",
			Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass MockTest extends TestCase {\n  public function testInteracts(): void { $svc->run(); }\n}\n",
		},
		// Swift
		{"declarations", "swift"}: {
			Path:     "DeclTests.swift",
			Positive: "import Testing\n@Test func works() { #expect(f(1) == 3) }\n",
			Control:  "import Testing\n@Test(.disabled(\"skip\")) func works() { #expect(f(1) == 3) }\n",
		},
		{"checks", "swift"}: {
			Path:     "CheckTests.swift",
			Positive: "import XCTest\nfinal class CheckTests: XCTestCase {\n  func testCheck() { XCTAssertEqual(f(1), 3) }\n}\n",
			Control:  "import XCTest\nfinal class CheckTests: XCTestCase {\n  func testCheck() { checkEqual(f(1), 3) }\n}\n",
		},
		{"fatality", "swift"}: {
			Path:     "FatalTests.swift",
			Positive: "import Testing\n@Test func fatal() throws { try #require(false); #expect(f(1) == 3) }\n",
			Control:  "import Testing\n@Test func fatal() throws { if false { try #require(false) }; #expect(f(1) == 3) }\n",
		},
		{"setup_scope", "swift"}: {
			Path:     "SetupTests.swift",
			Positive: "import XCTest\nfinal class SetupTests: XCTestCase {\n  var val: Int = 0\n  override func setUp() { self.val = f(1) }\n  func testReadsSetup() { XCTAssertEqual(val, 3) }\n}\n",
			Control:  "import XCTest\nfinal class SetupTests: XCTestCase {\n  var val: Int = 0\n  override func setUp() { self.val = 3 }\n  func testReadsSetup() { XCTAssertEqual(val, 3) }\n}\n",
		},
		{"declared_rows", "swift"}: {
			Path:     "RowsTests.swift",
			Positive: "import Testing\n@Test(arguments: [(1, 2), (2, 4)])\nfunc rows(input: Int, want: Int) { #expect(f(input) == want) }\n",
			Control:  "import Testing\n@Test func single() { #expect(f(1) == 2) }\n",
		},
		{"branches_and_loops", "swift"}: {
			Path:     "LoopTests.swift",
			Positive: "import XCTest\nfinal class LoopTests: XCTestCase {\n  func testRows() { let rows = fetch(); for row in rows { XCTAssertNotNil(row) } }\n}\n",
			Control:  "import XCTest\nfinal class LoopTests: XCTestCase {\n  func testRows() { let rows = fetch(); XCTAssertTrue(rows.count > 0); for row in rows { XCTAssertNotNil(row) } }\n}\n",
		},
		{"value_flow", "swift"}: {
			Path:     "FlowTests.swift",
			Positive: "import Testing\n@Test func flow() { let x = f(1); var y = g(x); #expect(y == 3) }\n",
			Control:  "import Testing\n@Test func flow() { let x = f(1); var y = g(x); y = 3; #expect(y == 3) }\n",
		},
		{"interactions", "swift"}: {
			Unsupported: "no built-in Swift mock framework table",
		},
		// C++
		{"declarations", "cpp"}: {
			Path:     "decl_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(DeclSuite, Works) { EXPECT_EQ(f(1), 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(DeclSuite, DISABLED_Works) { EXPECT_EQ(f(1), 3); }\n",
		},
		{"checks", "cpp"}: {
			Path:          "check_test.cc",
			Positive:      "#include <gtest/gtest.h>\nTEST(CheckSuite, Basic) { EXPECT_EQ(f(1), 3); }\n",
			Control:       "#include <gtest/gtest.h>\nTEST(CheckSuite, Basic) { check_equal(f(1), 3); }\n",
			VerifyControl: verifyCheckControl("check_equal"),
		},
		{"fatality", "cpp"}: {
			Path:     "fatal_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(FatalSuite, Stops) { FAIL(); EXPECT_EQ(f(1), 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(FatalSuite, Continues) { ADD_FAILURE(); EXPECT_EQ(f(1), 3); }\n",
		},
		{"setup_scope", "cpp"}: {
			Path: "setup_test.cc",
			Positive: `#include <gtest/gtest.h>
class CalcFixture : public ::testing::Test {
protected:
  int x;
  void SetUp() override { x = f(1); }
};
TEST_F(CalcFixture, ReadsSetup) {
  EXPECT_EQ(x, 3);
}
`,
			Control: `#include <gtest/gtest.h>
class CalcFixture : public ::testing::Test {
protected:
  int x;
  void SetUp() override { x = 3; }
};
TEST_F(CalcFixture, ReadsSetup) {
  EXPECT_EQ(x, 3);
}
`,
		},
		{"declared_rows", "cpp"}: {
			Path: "rows_test.cc",
			Positive: `#include <gtest/gtest.h>
class RowTest : public ::testing::TestWithParam<int> {};
TEST_P(RowTest, Checks) {
  EXPECT_EQ(f(1), GetParam());
}
INSTANTIATE_TEST_SUITE_P(Inst, RowTest, ::testing::Values(2, 4));
`,
			Control: `#include <gtest/gtest.h>
TEST(RowTest, Single) {
  EXPECT_EQ(f(1), 2);
}
`,
		},
		{"branches_and_loops", "cpp"}: {
			Path:     "loop_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(LoopSuite, Rows) { auto rows = fetch(); for (auto& row : rows) { EXPECT_NE(row, nullptr); } }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(LoopSuite, Rows) { auto rows = fetch(); EXPECT_GT(rows.size(), 0); for (auto& row : rows) { EXPECT_NE(row, nullptr); } }\n",
		},
		{"value_flow", "cpp"}: {
			Path:     "flow_test.cc",
			Positive: "#include <gtest/gtest.h>\nTEST(FlowSuite, Flow) { int x = f(1); int y = g(x); EXPECT_EQ(y, 3); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(FlowSuite, Flow) { int x = f(1); int y = g(x); y = 3; EXPECT_EQ(y, 3); }\n",
		},
		{"interactions", "cpp"}: {
			Path:     "mock_test.cc",
			Positive: "#include <gmock/gmock.h>\nTEST(MockSuite, Interacts) { EXPECT_CALL(svc, Run(1)).Times(1); svc.Run(1); }\n",
			Control:  "#include <gtest/gtest.h>\nTEST(MockSuite, Interacts) { svc.Run(1); }\n",
		},
	}

	for _, w := range []struct{ surface, ext string }{
		{"js", "js"},
		{"ts", "ts"},
		{"tsx", "tsx"},
	} {
		maps.Copy(cells, webCapabilityCells(w.surface, w.ext))
		p := func(stem string) string { return stem + ".test." + w.ext }
		cells[ConformanceKey{"receiver_methods", w.surface}] = ConformanceCell{
			Support:  map[string]string{"cart." + w.ext: "export class Cart { total() { return 2; } }\n"},
			Path:     p("cart"),
			Positive: `import { Cart } from "./cart"; test("total", () => { const c = new Cart(); expect(c.total()).toBe(2); })`,
			Control:  `test("total", () => { const c = unknownCart(); expect(c.total()).toBe(2); })`,
		}
		cells[ConformanceKey{"expected_failures", w.surface}] = ConformanceCell{
			Path:     p("throws"),
			Positive: `test("broad", () => { expect(() => f(1)).toThrow(); })`,
			Control:  `test("specific", () => { expect(() => f(1)).toThrow(RangeError); })`,
		}
		cells[ConformanceKey{"settlement", w.surface}] = ConformanceCell{
			Path:     p("settle"),
			Positive: `test("unsettled", () => { fetch(1).then((x) => { expect(x).toBe(3); }); })`,
			Control:  `test("settled", async () => { const x = await fetch(1); expect(x).toBe(3); })`,
		}
		cells[ConformanceKey{"snapshots", w.surface}] = ConformanceCell{
			Path:     p("snap"),
			Positive: `test("snap", () => { expect(f(1)).toMatchSnapshot(); })`,
			Control:  `test("value", () => { expect(f(1)).toBe(3); })`,
		}
		cells[ConformanceKey{"tolerances", w.surface}] = ConformanceCell{
			Path:     p("tol"),
			Positive: `import { expect } from "chai"; test("near", () => { expect(f(1)).to.be.closeTo(3, 0.1); })`,
			Control:  `import { expect } from "chai"; test("exact", () => { expect(f(1)).to.equal(3); })`,
		}
	}

	// Paired fixtures for receiver_methods across all non-web surfaces.
	cells[ConformanceKey{"receiver_methods", "go"}] = ConformanceCell{
		Support:       map[string]string{"cart.go": "package shop\ntype Cart struct{}\nfunc (c *Cart) Total() int { return 2 }\n"},
		Path:          "cart_test.go",
		Positive:      "package shop\nimport \"testing\"\nfunc TestCart(t *testing.T) { var c Cart; if c.Total() != 2 { t.Fatal(\"bad\") } }\n",
		Control:       "package shop\nimport \"testing\"\nfunc TestCart(t *testing.T) { c := unknownCart(); if c.Total() != 2 { t.Fatal(\"bad\") } }\n",
		Verify:        verifyReceiverMethod("c.Total", "equal", true),
		VerifyControl: verifyReceiverMethod("c.Total", "equal", false),
	}
	cells[ConformanceKey{"receiver_methods", "py"}] = ConformanceCell{
		Support:  map[string]string{"cart.py": "class Cart:\n    def total(self):\n        return 2\n"},
		Path:     "test_cart.py",
		Positive: "from cart import Cart\ndef test_cart():\n    c = Cart()\n    assert c.total() == 2\n",
		Control:  "def test_cart():\n    c = unknown_cart()\n    assert c.total() == 2\n",
	}
	cells[ConformanceKey{"receiver_methods", "rs"}] = ConformanceCell{
		Path:     "src/lib.rs",
		Positive: "pub struct Cart {}\nimpl Cart { pub fn new() -> Self { Cart {} } pub fn total(&self) -> i32 { 2 } }\n#[test] fn total() { let c = Cart::new(); assert_eq!(c.total(), 2); }\n",
		Control:  "#[test] fn total() { let c = unknown_cart(); assert_eq!(c.total(), 2); }\n",
	}
	cells[ConformanceKey{"receiver_methods", "java"}] = ConformanceCell{
		Support:  map[string]string{"src/main/java/shop/Cart.java": "package shop;\npublic class Cart { public int total() { return 2; } }\n"},
		Path:     "src/test/java/shop/CartTest.java",
		Positive: "package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass CartTest { @Test void total() { Cart c = new Cart(); assertEquals(2, c.total()); } }\n",
		Control:  "package shop;\nimport org.junit.jupiter.api.Test;\nimport static org.junit.jupiter.api.Assertions.*;\nclass CartTest { @Test void total() { var c = unknownCart(); assertEquals(2, c.total()); } }\n",
	}
	cells[ConformanceKey{"receiver_methods", "kt"}] = ConformanceCell{
		Support:  map[string]string{"src/main/kotlin/Cart.kt": "package shop\nclass Cart { fun total(): Int = 2 }\n"},
		Path:     "src/test/kotlin/CartTest.kt",
		Positive: "package shop\nimport kotlin.test.*\nclass CartTest { @Test fun total() { val c = Cart(); assertEquals(2, c.total()) } }\n",
		Control:  "package shop\nimport kotlin.test.*\nclass CartTest { @Test fun total() { val c = unknownCart(); assertEquals(2, c.total()) } }\n",
	}
	cells[ConformanceKey{"receiver_methods", "cs"}] = ConformanceCell{
		Support:       map[string]string{"Shop/Cart.cs": "namespace Shop { public class Cart { public int Total() => 2; } }\n"},
		Path:          "Shop.Tests/CartTests.cs",
		Positive:      "using Xunit;\nusing Shop;\nnamespace Shop.Tests { public class CartTests { [Fact] public void Total() { var c = new Cart(); Assert.Equal(2, c.Total()); } } }\n",
		Control:       "using Xunit;\nnamespace Shop.Tests { public class CartTests { [Fact] public void Total() { var c = UnknownCart(); Assert.Equal(2, c.Total()); } } }\n",
		Verify:        verifyReceiverMethod("c.Total", "equal", true),
		VerifyControl: verifyReceiverMethod("c.Total", "equal", false),
	}
	cells[ConformanceKey{"receiver_methods", "rb"}] = ConformanceCell{
		Support:  map[string]string{"lib/cart.rb": "class Cart\n  def total; 2; end\nend\n"},
		Path:     "spec/cart_spec.rb",
		Positive: "require 'cart'\nRSpec.describe Cart do\n  it 'total' do\n    c = Cart.new\n    expect(c.total).to eq 2\n  end\nend\n",
		Control:  "RSpec.describe 'Cart' do\n  it 'total' do\n    c = unknown_cart\n    expect(c.total).to eq 2\n  end\nend\n",
	}
	cells[ConformanceKey{"receiver_methods", "php"}] = ConformanceCell{
		Support:       map[string]string{"src/Cart.php": "<?php\nnamespace Shop;\nclass Cart { public function total(): int { return 2; } }\n"},
		Path:          "tests/CartTest.php",
		Positive:      "<?php\nuse PHPUnit\\Framework\\TestCase;\nuse Shop\\Cart;\nclass CartTest extends TestCase { public function testTotal(): void { $c = new Cart(); $this->assertSame(2, $c->total()); } }\n",
		Control:       "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass CartTest extends TestCase { public function testTotal(): void { $c = unknownCart(); $this->assertSame(2, $c->total()); } }\n",
		Verify:        verifyReceiverMethod("$c->total", "identity", true),
		VerifyControl: verifyReceiverMethod("$c->total", "identity", false),
	}
	cells[ConformanceKey{"receiver_methods", "swift"}] = ConformanceCell{
		Support:  map[string]string{"Sources/Shop/Cart.swift": "public final class Cart { public init() {} public func total() -> Int { return 2 } }\n"},
		Path:     "Tests/ShopTests/CartTests.swift",
		Positive: "import XCTest\n@testable import Shop\nfinal class CartTests: XCTestCase { func testTotal() { let c = Cart(); XCTAssertEqual(c.total(), 2) } }\n",
		Control:  "import XCTest\nfinal class CartTests: XCTestCase { func testTotal() { let c = unknownCart(); XCTAssertEqual(c.total(), 2) } }\n",
	}
	cells[ConformanceKey{"receiver_methods", "cpp"}] = ConformanceCell{
		Support:  map[string]string{"cart.h": "struct Cart { int total() const { return 2; } };\n"},
		Path:     "cart_test.cc",
		Positive: "#include <gtest/gtest.h>\n#include \"cart.h\"\nTEST(Cart, Total) { Cart c; EXPECT_EQ(c.total(), 2); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(Cart, Total) { auto c = unknownCart(); EXPECT_EQ(c.total(), 2); }\n",
	}

	// Paired fixtures for baseline-supported derived capabilities on non-web surfaces.
	cells[ConformanceKey{"expected_failures", "py"}] = ConformanceCell{
		Path:     "test_throws.py",
		Positive: "import pytest\ndef test_broad():\n    with pytest.raises(Exception):\n        f(1)\n",
		Control:  "import pytest\ndef test_specific():\n    with pytest.raises(ValueError):\n        f(1)\n",
	}
	cells[ConformanceKey{"expected_failures", "rs"}] = ConformanceCell{
		Path:     "throws_test.rs",
		Positive: "#[test]\n#[should_panic]\nfn test_broad() {\n    f(1);\n}\n",
		Control:  "#[test]\n#[should_panic(expected = \"boom\")]\nfn test_specific() {\n    f(1);\n}\n",
	}
	cells[ConformanceKey{"settlement", "go"}] = ConformanceCell{
		Path:     "settle_test.go",
		Positive: "package p\nimport \"testing\"\nfunc TestUnsettled(t *testing.T) {\n\tgo func() {\n\t\tif f(1) != 3 {\n\t\t\tt.Errorf(\"bad\")\n\t\t}\n\t}()\n}\n",
		Control:  "package p\nimport \"testing\"\nfunc TestSettled(t *testing.T) {\n\tif f(1) != 3 {\n\t\tt.Errorf(\"bad\")\n\t}\n}\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && !hasDetachedRegion(tests) && hasEqualCallLiteral(tests, "f", "3")
		},
	}
	cells[ConformanceKey{"tolerances", "py"}] = ConformanceCell{
		Path:     "test_tol.py",
		Positive: "from numpy.testing import assert_allclose\ndef test_near():\n    assert_allclose(f(1), 3.0)\n",
		Control:  "def test_exact():\n    assert f(1) == 3.0\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3.0")
		},
	}
	cells[ConformanceKey{"tolerances", "php"}] = ConformanceCell{
		Path:     "TolTest.php",
		Positive: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TolTest extends TestCase {\n  public function testNear() {\n    $this->assertEqualsWithDelta(3.0, f(1), 0.1);\n  }\n}\n",
		Control:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass TolTest extends TestCase {\n  public function testExact() {\n    $this->assertEquals(3.0, f(1));\n  }\n}\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3.0")
		},
	}
	cells[ConformanceKey{"tolerances", "cpp"}] = ConformanceCell{
		Path:     "tol_test.cc",
		Positive: "#include <gtest/gtest.h>\nTEST(TolSuite, Near) { EXPECT_NEAR(f(1), 3.0, 0.1); }\n",
		Control:  "#include <gtest/gtest.h>\nTEST(TolSuite, Exact) { EXPECT_EQ(f(1), 3); }\n",
	}
	cells[ConformanceKey{"tolerances", "go"}] = ConformanceCell{
		Path:     "tol_test.go",
		Positive: "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestNear(t *testing.T) {\n\tassert.InDelta(t, 3.0, f(1), 0.1)\n}\n",
		Control:  "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestExact(t *testing.T) {\n\tassert.Equal(t, 3.0, f(1))\n}\n",
		VerifyControl: func(tests []*Test) bool {
			return len(tests) == 1 && hasEqualCallLiteral(tests, "f", "3.0")
		},
	}
	cells[ConformanceKey{"lenient_marks", "py"}] = ConformanceCell{
		Path:     "test_mark.py",
		Positive: "import pytest\n@pytest.mark.xfail\ndef test_lenient():\n    assert f(1) == 3\n",
		Control:  "import pytest\n@pytest.mark.xfail(strict=True)\ndef test_strict():\n    assert f(1) == 3\n",
	}

	addPrimitiveConformanceCells(cells)
	fillUnsupportedConformanceCells(cells, conventions)
	return cells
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
		Control:  "import shop\ndef test_plain():\n    assert shop.price(5) == 10\n",
	}
	for _, spec := range []struct{ surface, ext string }{{"js", "js"}, {"ts", "ts"}, {"tsx", "tsx"}} {
		cells[ConformanceKey{"target_patching", spec.surface}] = ConformanceCell{
			Support:  map[string]string{"shop." + spec.ext: `export function price(x) { return x * 2; }`},
			Path:     "patch.test." + spec.ext,
			Positive: `import * as shop from "./shop"; test("patch", () => { vi.spyOn(shop, "price"); expect(shop.price(5)).toBe(10); })`,
			Control:  `import * as shop from "./shop"; test("plain", () => { expect(shop.price(5)).toBe(10); })`,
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
	return out
}
