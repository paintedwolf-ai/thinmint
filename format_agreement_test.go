package main

import (
	"fmt"
	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// SARIFReport is the typed subset of SARIF 2.1.0 validated by SI09 invariants.
type SARIFReport struct {
	Version string     `json:"version"`
	Runs    []SARIFRun `json:"runs"`
}

// SARIFRun is one run entry in a SARIF 2.1.0 report.
type SARIFRun struct {
	Tool struct {
		Driver struct {
			Name  string `json:"name"`
			Rules []struct {
				ID   string `json:"id"`
				Help struct {
					Text string `json:"text"`
				} `json:"help"`
			} `json:"rules"`
		} `json:"driver"`
	} `json:"tool"`
	Results []SARIFResult `json:"results"`
}

// SARIFResult is one result entry in a SARIF 2.1.0 report.
type SARIFResult struct {
	RuleID  string `json:"ruleId"`
	Message struct {
		Text string `json:"text"`
	} `json:"message"`
	Locations []struct {
		PhysicalLocation struct {
			ArtifactLocation struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
			Region struct {
				StartLine int `json:"startLine"`
			} `json:"region"`
		} `json:"physicalLocation"`
	} `json:"locations"`
	PartialFingerprints map[string]string `json:"partialFingerprints"`
	Properties          struct {
		Claim string `json:"claim"`
		Test  string `json:"test"`
	} `json:"properties"`
}

// CheckFormatAgreement verifies cross-format identity agreement (exact
// RuleID|FindingID|Claim multisets), SARIF 2.1.0 structural validity, and
// per-finding claim class, in-bounds file span, and filled advice without
// comparing report text snapshots.
func CheckFormatAgreement(jRep engine.Report, sRep SARIFReport, repoRoot string) []string {
	var errs []string
	var jsonKeys []string
	lineCache := map[string]int{}
	fileLines := func(rel string) (int, bool) {
		if n, ok := lineCache[rel]; ok {
			return n, true
		}
		if repoRoot == "" {
			return 0, true
		}
		raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err != nil {
			return 0, false
		}
		if len(raw) == 0 {
			lineCache[rel] = 0
			return 0, true
		}
		trimmed := strings.TrimSuffix(string(raw), "\n")
		n := strings.Count(trimmed, "\n") + 1
		lineCache[rel] = n
		return n, true
	}

	for _, g := range jRep.Groups {
		for _, f := range g.Findings {
			if f.ID == "" {
				errs = append(errs, fmt.Sprintf("JSON finding %s|%s has empty ID", g.Test, f.Rule.ID))
			}
			if f.Rule.Claim != "cannot_fail" && f.Rule.Claim != "admits" {
				errs = append(errs, fmt.Sprintf("JSON finding %s has invalid claim class %q", f.ID, f.Rule.Claim))
			}
			if strings.TrimSpace(f.Rule.Advice) == "" || strings.Contains(f.Rule.Advice, "{{") || strings.Contains(f.Rule.Advice, "<TODO>") {
				errs = append(errs, fmt.Sprintf("JSON finding %s has empty or unfilled advice %q", f.ID, f.Rule.Advice))
			}
			if f.Span.Path == "" || f.Span.Line < 1 {
				errs = append(errs, fmt.Sprintf("JSON finding %s has invalid span %s:%d", f.ID, f.Span.Path, f.Span.Line))
			} else if maxLine, ok := fileLines(f.Span.Path); !ok {
				errs = append(errs, fmt.Sprintf("JSON finding %s span path %q does not exist under repo root", f.ID, f.Span.Path))
			} else if maxLine > 0 && f.Span.Line > maxLine {
				errs = append(errs, fmt.Sprintf("JSON finding %s span line %d exceeds %s line count %d", f.ID, f.Span.Line, f.Span.Path, maxLine))
			}
			wantURI := (&url.URL{Path: "./" + f.Span.Path}).String()
			jsonKeys = append(jsonKeys, fmt.Sprintf("%s|%s|%s|%s:%d", f.Rule.ID, f.ID, f.Rule.Claim, wantURI, f.Span.Line))
		}
	}
	slices.Sort(jsonKeys)
	if len(jsonKeys) == 0 {
		errs = append(errs, "JSON report produced zero findings")
	}

	if sRep.Version != "2.1.0" {
		errs = append(errs, fmt.Sprintf("SARIF version = %q, want 2.1.0", sRep.Version))
	}
	if len(sRep.Runs) == 0 {
		errs = append(errs, "SARIF report has no runs")
		return errs
	}
	var sarifKeys []string
	for _, run := range sRep.Runs {
		if run.Tool.Driver.Name != "thinmint" {
			errs = append(errs, fmt.Sprintf("SARIF tool.driver.name = %q, want thinmint", run.Tool.Driver.Name))
		}
		declaredRules := map[string]bool{}
		for _, r := range run.Tool.Driver.Rules {
			declaredRules[r.ID] = true
			if strings.TrimSpace(r.Help.Text) == "" {
				errs = append(errs, fmt.Sprintf("SARIF driver rule %q missing help advice text", r.ID))
			}
		}
		for _, res := range run.Results {
			if !declaredRules[res.RuleID] {
				errs = append(errs, fmt.Sprintf("SARIF result ruleId %q missing from tool.driver.rules", res.RuleID))
			}
			if strings.TrimSpace(res.Message.Text) == "" {
				errs = append(errs, fmt.Sprintf("SARIF result %q has empty message.text", res.RuleID))
			}
			if len(res.Locations) == 0 || res.Locations[0].PhysicalLocation.ArtifactLocation.URI == "" || res.Locations[0].PhysicalLocation.Region.StartLine < 1 {
				errs = append(errs, fmt.Sprintf("SARIF result %q missing valid physicalLocation", res.RuleID))
			}
			fp := res.PartialFingerprints["thinmint/v1"]
			if fp == "" {
				errs = append(errs, fmt.Sprintf("SARIF result %q missing partialFingerprints[thinmint/v1]", res.RuleID))
			}
			var uri string
			var startLine int
			if len(res.Locations) > 0 {
				uri = res.Locations[0].PhysicalLocation.ArtifactLocation.URI
				startLine = res.Locations[0].PhysicalLocation.Region.StartLine
			}
			sarifKeys = append(sarifKeys, fmt.Sprintf("%s|%s|%s|%s:%d", res.RuleID, fp, res.Properties.Claim, uri, startLine))
		}
	}
	slices.Sort(sarifKeys)
	if !slices.Equal(jsonKeys, sarifKeys) {
		errs = append(errs, fmt.Sprintf("cross-format finding identity/claim drift: JSON=%v SARIF=%v", jsonKeys, sarifKeys))
	}
	return errs
}

func TestSeededCrossFormatIdentityAndFieldDrift(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sample_test.py"), []byte("def test_a():\n    assert True\ndef test_b():\n    assert True\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	validJSON := engine.Report{
		Groups: []*engine.Group{
			{
				Test: "test_a",
				Findings: []engine.Finding{{
					ID:   "fp-a",
					Span: graph.Span{Path: "sample_test.py", Line: 2},
					Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Check the computed result."},
				}},
			},
			{
				Test: "test_b",
				Findings: []engine.Finding{{
					ID:   "fp-b",
					Span: graph.Span{Path: "sample_test.py", Line: 4},
					Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Check the computed result."},
				}},
			},
		},
	}

	makeSARIF := func(fpA, fpB, claimA, version string) SARIFReport {
		var s SARIFReport
		s.Version = version
		var run SARIFRun
		run.Tool.Driver.Name = "thinmint"
		run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, struct {
			ID   string `json:"id"`
			Help struct {
				Text string `json:"text"`
			} `json:"help"`
		}{
			ID: "T405",
			Help: struct {
				Text string `json:"text"`
			}{Text: "Check the computed result."},
		})
		addRes := func(fp, claim string, line int) {
			var res SARIFResult
			res.RuleID = "T405"
			res.Message.Text = "Always true."
			res.PartialFingerprints = map[string]string{"thinmint/v1": fp}
			res.Properties.Claim = claim
			res.Locations = append(res.Locations, struct {
				PhysicalLocation struct {
					ArtifactLocation struct {
						URI string `json:"uri"`
					} `json:"artifactLocation"`
					Region struct {
						StartLine int `json:"startLine"`
					} `json:"region"`
				} `json:"physicalLocation"`
			}{})
			res.Locations[0].PhysicalLocation.ArtifactLocation.URI = "./sample_test.py"
			res.Locations[0].PhysicalLocation.Region.StartLine = line
			run.Results = append(run.Results, res)
		}
		addRes(fpA, claimA, 2)
		addRes(fpB, "cannot_fail", 4)
		s.Runs = []SARIFRun{run}
		return s
	}

	// Valid control passes.
	if errs := CheckFormatAgreement(validJSON, makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0"), dir); len(errs) != 0 {
		t.Fatalf("expected valid JSON/SARIF agreement to pass, got %v", errs)
	}

	// Reordering complete SARIF results (each carrying its own fingerprint + site) passes.
	reordered := makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0")
	reordered.Runs[0].Results[0], reordered.Runs[0].Results[1] = reordered.Runs[0].Results[1], reordered.Runs[0].Results[0]
	if errs := CheckFormatAgreement(validJSON, reordered, dir); len(errs) != 0 {
		t.Fatalf("expected reordered complete SARIF results to pass, got %v", errs)
	}

	// Seeded violation 1: swapping ONLY the two fingerprints across sites
	// (fp-b at line 2, fp-a at line 4) fails.
	if errs := CheckFormatAgreement(validJSON, makeSARIF("fp-b", "fp-a", "cannot_fail", "2.1.0"), dir); len(errs) == 0 {
		t.Fatal("expected swapping fingerprints across sites to fail CheckFormatAgreement")
	}

	// Seeded violation 2: claim class mismatch between JSON and SARIF fails.
	if errs := CheckFormatAgreement(validJSON, makeSARIF("fp-a", "fp-b", "admits", "2.1.0"), dir); len(errs) == 0 {
		t.Fatal("expected claim class drift across formats to fail")
	}

	// Seeded violation 3: out-of-bounds span line (line 5 on a 4-line file ending
	// in a trailing newline) fails even when JSON and SARIF agree on the span.
	badSpan := validJSON
	badSpan.Groups = []*engine.Group{
		{
			Test: "test_a",
			Findings: []engine.Finding{{
				ID:   "fp-a",
				Span: graph.Span{Path: "sample_test.py", Line: 5},
				Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Check the computed result."},
			}},
		},
		validJSON.Groups[1],
	}
	badSpanSARIF := makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0")
	badSpanSARIF.Runs[0].Results[0].Locations[0].PhysicalLocation.Region.StartLine = 5
	if errs := CheckFormatAgreement(badSpan, badSpanSARIF, dir); len(errs) == 0 {
		t.Fatal("expected out-of-bounds span line (trailing newline off-by-one) to fail")
	}

	// Seeded violation 4: unfilled placeholder in advice fails.
	badAdvice := validJSON
	badAdvice.Groups = []*engine.Group{{
		Test: "test_a",
		Findings: []engine.Finding{{
			ID:   "fp-a",
			Span: graph.Span{Path: "sample_test.py", Line: 2},
			Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Advice: "Replace {{placeholder}}."},
		}},
	}}
	if errs := CheckFormatAgreement(badAdvice, makeSARIF("fp-a", "fp-b", "cannot_fail", "2.1.0"), dir); len(errs) == 0 {
		t.Fatal("expected unfilled advice placeholder to fail")
	}
}
