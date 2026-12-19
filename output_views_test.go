package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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
		Run:         engine.Run{Version: "1", Source: private, Catalog: private, Base: private, Warnings: []string{private}},
		Groups:      []*engine.Group{group},
		Diagnostics: []engine.Diagnostic{{Test: private, Declaration: span, Language: "py", Framework: "pytest", Causes: []engine.Cause{{Reason: "unknown", Site: span}}}},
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
