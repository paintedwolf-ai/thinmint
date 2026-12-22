package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestInputEchoSeverityPartition(t *testing.T) {
	files := map[string]string{
		"prod.py": "def tag(x):\n    return str(x + \"!\")\n",
		"test_partition.py": "from prod import tag\n" +
			"def test_full_echo():\n" +
			"    assert \"red\" in tag(\"red\")\n" +
			"def test_partial_echo():\n" +
			"    assert \"re\" in tag(\"red\")\n",
	}
	scanRevisions(t, files, files)
	p, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(p, engine.Options{
		Severity: "low",
		Workers:  1,
		Rules:    []string{"T301", "T307"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Run.Tests != 2 {
		t.Fatalf("discovered tests = %d, want 2", rep.Run.Tests)
	}

	got := map[string]map[string]string{}
	for _, g := range rep.Groups {
		if got[g.Test] == nil {
			got[g.Test] = map[string]string{}
		}
		for _, f := range g.Findings {
			got[g.Test][f.Rule.ID] = f.Rule.Severity
		}
	}

	// Full input echo ("red" in tag("red")) must match T301 (high) and clear T307.
	if sev, ok := got["test_full_echo"]["T301"]; !ok || sev != "high" {
		t.Errorf("test_full_echo findings = %v, want T301 (high)", got["test_full_echo"])
	}
	if _, dup := got["test_full_echo"]["T307"]; dup {
		t.Errorf("test_full_echo must clear T307, got %v", got["test_full_echo"])
	}

	// Partial input echo ("re" in tag("red")) must match T307 (medium) and clear T301.
	if sev, ok := got["test_partial_echo"]["T307"]; !ok || sev != "medium" {
		t.Errorf("test_partial_echo findings = %v, want T307 (medium)", got["test_partial_echo"])
	}
	if _, esc := got["test_partial_echo"]["T301"]; esc {
		t.Errorf("test_partial_echo must clear T301, got %v", got["test_partial_echo"])
	}
}
