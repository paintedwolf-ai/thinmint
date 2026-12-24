package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A recovered scanner defect can leave counts and even findings intact.
func mustScan(t *testing.T, plan *query.Plan, opts engine.Options) *engine.Report {
	t.Helper()
	report, err := engine.Scan(plan, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Run.Errors) != 0 {
		t.Fatalf("scanner errors: %+v", report.Run.Errors)
	}
	return report
}
