package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// probeRule writes a test-scope rule. Paired with its negation, silence from
// both distinguishes unknown from false in scan output.
func probeRule(id, from, where string) string {
	return "- id: " + id + "\n  title: " + id + "\n  scope: test\n  severity: low\n  claim: cannot_fail\n" +
		"  select:\n    from: " + from + "\n    as: x\n    where: " + where + "\n" +
		"  witness: source_span\n  risk: Probe.\n  advice: None.\n"
}

// scanProbes returns the probe IDs reported for each test.
func scanProbes(t *testing.T, files map[string]string, rules ...string) map[string][]string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probes.yaml")
	if err := os.WriteFile(path, []byte("schema: thinmint.rules/v1\nrules:\n"+strings.Join(rules, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := compile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	initFactTestRepo(t, files)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Truncated != 0 {
		t.Fatalf("truncated: %v", rep.Run.Warnings)
	}
	got := map[string][]string{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if !slices.Contains(got[g.Test], f.Rule.ID) {
				got[g.Test] = append(got[g.Test], f.Rule.ID)
			}
		}
	}
	return got
}

// truthOf reads a probe, its negation and a presence probe back as one value.
func truthOf(ids []string) string {
	holds, denied := slices.Contains(ids, "HOLDS"), slices.Contains(ids, "DENIED")
	switch {
	case !slices.Contains(ids, "PRESENT"):
		return "absent"
	case holds && denied:
		return "both"
	case holds:
		return "true"
	case denied:
		return "false"
	}
	return "unknown"
}

func TestComplementaryGuardTruth(t *testing.T) {
	guards := func(where string) string { return "{exists: {from: x.controls, as: g, where: " + where + "}}" }
	probes := []string{
		probeRule("PRESENT", "test.checks", guards("{any: [{fact: [literal, g]}, {not: {fact: [literal, g]}}]}")),
		probeRule("HOLDS", "test.checks", guards("{fact: [complementary, x, g]}")),
		probeRule("DENIED", "test.checks", guards("{not: {fact: [complementary, x, g]}}")),
	}
	cases := []struct{ name, want, setup, guard, check string }{
		{"test_same_order", "true", "", "r != 2", "r == 2"},
		{"test_swapped", "true", "", "2 != r", "r == 2"},
		{"test_disjunction", "true", "", "r != 2 or ready", "r == 2"},
		{"test_conjunction", "unknown", "", "r != 2 and ghost()", "r == 2"},
		{"test_truthiness", "true", "", "r", "not r"},
		{"test_entailed", "true", "", "r != 3", "r != 2"},
		{"test_same_relation", "false", "", "r == 2", "r == 2"},
		{"test_other_literal", "false", "", "r != 3", "r == 2"},
		{"test_same_truthiness", "false", "", "r", "r"},
		{"test_part_of_missing", "false", "", "r is not None", "r.size == 2"},

		// A name settles nothing until its value resolves, and then only when
		// that value does not derive from the checked result.
		{"test_resolved_name", "false", "flag = tax(1) > 2", "flag", "r == 2"},
		{"test_name_of_complement", "true", "flag = r != 2", "flag", "r == 2"},
		{"test_name_reads_result", "unknown", "flag = r > 2", "flag", "r == 2"},
		{"test_name_of_unresolved_call", "unknown", "flag = ghost(1)", "flag", "r == 2"},
		{"test_name_from_parameter", "unknown", "flag = tax(n)", "flag", "r == 2"},
		{"test_parameter", "unknown", "", "n", "r == 2"},
		{"test_unresolved_name", "unknown", "", "ready", "r == 2"},
		{"test_names", "unknown", "", "ready", "status == 2"},
		{"test_named_equality", "unknown", "", "ready == 3", "status == 2"},
		{"test_unresolved_result", "unknown", "g = ghost(n)", "ready", "g == 2"},

		// Two parts of one result vary separately. A part and its whole do not.
		{"test_other_part", "false", "g = ghost(n)", "g.kind == 'a'", "g.total == 2"},
		{"test_other_index", "false", "g = ghost(n)", "g[0] == 'a'", "g[1] == 2"},
		{"test_dynamic_index", "unknown", "g = ghost(n)", "g[ready] == 'a'", "g[1] == 2"},
		{"test_whole", "unknown", "g = ghost(n)", "g.kind == 'a'", "g != 2"},
		{"test_derived", "unknown", "g = ghost(n)", "ghost(g) != 0", "g == 2"},
		{"test_reread", "unknown", "g = ghost(n)", "g.kind != 'a'", "g.kind == 'a'"},
		{"test_repeated_call", "unknown", "", "price(1) != 2", "price(1) == 2"},
		{"test_other_production", "false", "", "tax(1) != 2", "price(1) == 2"},

		{"test_unresolved", "unknown", "", "ghost()", "r == 2"},
		{"test_type_test", "unknown", "", "isinstance(r, int)", "r == 2"},
		{"test_ordering", "unknown", "", "r > 2", "r == 2"},
	}
	src := "from shop import price, tax\n"
	for _, c := range cases {
		src += "\ndef " + c.name + "(n):\n    r = price(1)\n"
		if c.setup != "" {
			src += "    " + c.setup + "\n"
		}
		src += "    if " + c.guard + ":\n        assert " + c.check + "\n"
	}
	got := scanProbes(t, map[string]string{"shop.py": "def price(x):\n    return x * 2\n\ndef tax(x):\n    return x * 3\n", "test_guard.py": src}, probes...)
	for _, c := range cases {
		if truth := truthOf(got[c.name]); truth != c.want {
			t.Errorf("if %s: assert %s: complementary = %s, want %s", c.guard, c.check, truth, c.want)
		}
	}
}

func TestFlowThroughUnresolvedCallIsUnknown(t *testing.T) {
	const subject = "{fact: [production, x]}, "
	flow := func(where string) string {
		return "{all: [" + subject + "{exists: {from: test.operations, as: s, where: {all: [{fact: [production, s]}, {not: {fact: [same, s, x]}}, {exists: {from: s.results, as: a, where: {exists: {from: x.arguments, as: b, where: " + where + "}}}}]}}}]}"
	}
	probes := []string{
		probeRule("PRESENT", "test.operations", "{all: ["+subject+"{exists: {from: x.arguments, as: b, where: {not: {fact: [literal, b]}}}}]}"),
		probeRule("HOLDS", "test.operations", flow("{fact: [flows_to, a, b]}")),
		probeRule("DENIED", "test.operations", "{all: ["+subject+"{exists: {from: x.arguments, as: b, where: {not: {fact: [literal, b]}}}}, {exists: {from: test.operations, as: s, where: {all: [{fact: [production, s]}, {not: {fact: [same, s, x]}}, {exists: {from: s.results, as: a, where: {exists: {from: x.arguments, as: b, where: {not: {fact: [flows_to, a, b]}}}}}}]}}}]}"),
	}
	cases := []struct{ name, want, step string }{
		{"test_direct", "true", "b = a"},
		{"test_resolved", "true", "b = shift(a)"},
		{"test_ghost", "unknown", "b = ghost(a)"},
		{"test_unrelated", "false", "b = shift(1)"},
	}
	src := "from shop import first, last\n\ndef shift(v):\n    return v + 1\n"
	for _, c := range cases {
		src += "\ndef " + c.name + "():\n    a = first(1)\n    " + c.step + "\n    assert last(b) == 3\n"
	}
	got := scanProbes(t, map[string]string{"shop.py": "def first(x):\n    return x * 2\n\ndef last(x):\n    return x * 3\n", "test_flow.py": src}, probes...)
	for _, c := range cases {
		if truth := truthOf(got[c.name]); truth != c.want {
			t.Errorf("%s: flows_to = %s, want %s", c.step, truth, c.want)
		}
	}
}
