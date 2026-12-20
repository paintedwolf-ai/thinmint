package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRecommendationsAndAcknowledgements(t *testing.T) {
	fAdmits := Finding{
		ID:   "id-admits",
		Rule: query.Rule{ID: "T101", Claim: "admits", Advice: "Check the concrete value."},
		Witness: &Witness{
			Type:  "typed_value",
			Value: "[]",
		},
	}
	populateRecommendation(&fAdmits)
	if fAdmits.RecommendedCheck != "cardinality or equality" {
		t.Fatalf("expected cardinality or equality, got %q", fAdmits.RecommendedCheck)
	}
	if !strings.Contains(fAdmits.Recommendation, "[]") {
		t.Fatalf("expected witness in recommendation, got %q", fAdmits.Recommendation)
	}

	fCertain := Finding{
		ID:   "id-certain",
		Rule: query.Rule{ID: "T405", Claim: "cannot_fail", Severity: "high", Advice: "Compare against the subject under test."},
	}
	populateRecommendation(&fCertain)

	rep := &Report{
		Groups: []*Group{
			{ID: "g1", Test: "TestA", Findings: []Finding{fCertain}},
			{ID: "g2", Test: "TestB", Findings: []Finding{fAdmits}},
		},
	}

	// Gate fails on unacknowledged cannot_fail, ignores admits.
	if got := rep.GateFindings(false); len(got) != 1 || got[0].ID != "id-certain" {
		t.Fatalf("expected 1 gated finding (id-certain), got %+v", got)
	}

	// Load explicit acknowledgement file and suppress id-certain.
	ackFile := filepath.Join(t.TempDir(), "ack.yaml")
	ackYAML := "schema: thinmint.ack/v1\nacknowledged:\n  - id: id-certain\n    reason: Intentional smoke check\n"
	if err := os.WriteFile(ackFile, []byte(ackYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	acks, err := LoadAcknowledgements(ackFile)
	if err != nil {
		t.Fatal(err)
	}
	rep.ApplyAcknowledgements(acks)
	if rep.Run.Acknowledged != 1 || len(rep.Acknowledged) != 1 {
		t.Fatalf("expected 1 acknowledged finding, got %d", rep.Run.Acknowledged)
	}
	if len(rep.Groups) != 1 || rep.Groups[0].ID != "g2" {
		t.Fatalf("expected only g2 remaining after ack, got %+v", rep.Groups)
	}
	if got := rep.GateFindings(false); len(got) != 0 {
		t.Fatalf("expected 0 gated findings after ack, got %+v", got)
	}
}
