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
