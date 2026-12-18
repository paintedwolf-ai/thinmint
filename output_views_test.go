package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/evaluation"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func exampleReport(private string) *engine.Report {
	span := graph.Span{Path: private, Line: 3, Column: 4}
	ruleSpan := query.Span{File: private, Line: 1, Column: 1}
	rule := query.Rule{ID: "T1", Span: ruleSpan, Severity: "medium", Title: private, Advice: private, Risk: private}
	finding := engine.Finding{
		ID:       "f-" + private,
		Rule:     rule,
		Evidence: private,
		Span:     span,
		Related:  []graph.Span{{Path: private, Line: 1}},
		Witness: &engine.Witness{
			Type:         "typed_value",
			Value:        private,
			Assumptions:  private,
			AssumedCalls: []engine.AssumedCall{{Name: private, Span: span}},
		},
		Proof: []query.Step{{Op: private, Args: []string{private}, Span: ruleSpan, Truth: query.True}},
	}
	group := &engine.Group{ID: "g-" + private, Test: private, Declaration: span, Severity: "medium", Reasons: []string{private}, Findings: []engine.Finding{finding}}
	return &engine.Report{
		Run:       engine.Run{Version: "1", Source: private, Catalog: private, Base: private, Warnings: []string{private}},
		Groups:    []*engine.Group{group},
		Inventory: []evaluation.Unit{{SourceHash: private, Declaration: private, Path: private, Framework: private}},
	}
}

func TestReviewEscapesHostileSource(t *testing.T) {
	payload := "</script><script>alert(1)</script>"
	var w bytes.Buffer
	if err := writeHTML(&w, exampleReport(payload)); err != nil {
		t.Fatal(err)
	}
	if strings.Count(w.String(), "<script>") != 1 || strings.Contains(w.String(), payload) {
		t.Fatal("rendered an executable source fragment")
	}
}

func TestRedactionIsConsistentAcrossViews(t *testing.T) {
	const secret = "sensitiveXYZ"
	r := exampleReport(secret)
	redact(r)
	var out bytes.Buffer
	for _, data := range []any{r, r.Inventory} {
		if err := json.NewEncoder(&out).Encode(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeHTML(&out, r); err != nil {
		t.Fatal(err)
	}
	if err := writeSARIF(&out, r); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), secret) {
		t.Fatal("sensitive data escaped")
	}
	g := r.Groups[0]
	f := g.Findings[0]
	if g.Test != r.Inventory[0].Declaration || g.Declaration.Path != f.Span.Path || f.Span.Path != f.Related[0].Path || f.Span.Line != 3 || f.Witness.Type != "typed_value" || f.Rule.ID != "T1" || f.Proof[0].Truth != query.True {
		t.Fatal("lost pseudonymous relationship or typed evidence")
	}
}

func TestSARIFEvidenceAndIncompleteScan(t *testing.T) {
	var out bytes.Buffer
	report := exampleReport("bad #1?%.go")
	if err := writeSARIF(&out, report); err != nil {
		t.Fatal(err)
	}
	var s struct {
		Runs []struct {
			Invocations []struct{ ToolExecutionNotifications []any }
			Results     []struct {
				PartialFingerprints map[string]string
				Locations           []struct {
					PhysicalLocation struct{ ArtifactLocation struct{ URI string } }
				}
				RelatedLocations []any
				CodeFlows        []struct{ ThreadFlows []struct{ Locations []any } }
			}
		}
	}
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Runs) != 1 || len(s.Runs[0].Results) != 1 || len(s.Runs[0].Invocations) != 1 || len(s.Runs[0].Invocations[0].ToolExecutionNotifications) != 2 {
		t.Fatal(s)
	}
	result := s.Runs[0].Results[0]
	if len(result.Locations) != 1 || result.Locations[0].PhysicalLocation.ArtifactLocation.URI != "./bad%20%231%3F%25.go" || result.PartialFingerprints["thinmint/v1"] != report.Groups[0].Findings[0].ID || len(result.RelatedLocations) != 1 || len(result.CodeFlows) != 1 || len(result.CodeFlows[0].ThreadFlows) != 1 || len(result.CodeFlows[0].ThreadFlows[0].Locations) != 2 {
		t.Fatal(result)
	}
}

func TestQuietCompleteDiagnostics(t *testing.T) {
	files := map[string]string{
		"calc.py": `def items(n):
    return list(range(n))
def double(n):
    return n * 2
`,
		"test_calc.py": `from calc import items, double

def test_cardinality():
    x = items(2)
    assert len(x) == 2

def test_equality():
    x = double(3)
    assert x == 6

def test_unknown_consumer():
    x = items(2)
    verify(x)
    assert len(x) == 2

def test_flagged():
    x = double(3)
    assert True
`,
	}
	r := lossScan(t, nil, files)
	b := r.Breakdown()
	py := b.QuietComplete["py"]
	if len(py["cardinality"]) != 1 || py["cardinality"][0].Test != "test_cardinality" {
		t.Fatalf("expected test_cardinality under cardinality, got %+v", py["cardinality"])
	}
	if len(py["equality"]) != 1 || py["equality"][0].Test != "test_equality" {
		t.Fatalf("expected test_equality under equality, got %+v", py["equality"])
	}
	for kind, list := range py {
		for _, q := range list {
			if q.Test == "test_unknown_consumer" || q.Test == "test_flagged" {
				t.Errorf("unexpected %s in quiet_complete[%s]", q.Test, kind)
			}
		}
	}
	inv := map[string][]string{}
	for _, u := range r.Inventory {
		inv[u.Declaration] = u.Strongest
	}
	if len(inv["test_cardinality"]) != 1 || inv["test_cardinality"][0] != "cardinality" {
		t.Errorf("inventory strongest for test_cardinality = %v, want [cardinality]", inv["test_cardinality"])
	}
	if len(inv["test_equality"]) != 1 || inv["test_equality"][0] != "equality" {
		t.Errorf("inventory strongest for test_equality = %v, want [equality]", inv["test_equality"])
	}
	if len(inv["test_unknown_consumer"]) != 0 {
		t.Errorf("inventory strongest for test_unknown_consumer = %v, want empty", inv["test_unknown_consumer"])
	}
}
