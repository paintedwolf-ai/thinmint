package main

import (
	"testing"

	"github.com/paintedwolf-ai/thin/internal/analyze"
)

func TestQueueRanksWholeTestsAndPreservesEvidence(t *testing.T) {
	readings := []analyze.Finding{
		{Test: "shared", TestLine: 4, Severity: "low", Rule: "T201"},
		{Test: "other", TestLine: 11, Severity: "medium", Rule: "T101"},
		{Test: "shared", TestLine: 4, Severity: "high", Rule: "T404", Incomplete: true},
		{Test: "shared", TestLine: 30, Severity: "low", Rule: "T201"},
	}
	items := queue(readings)
	if len(items) != 3 || items[0].Line != 4 || items[0].Severity != "high" || !items[0].Incomplete || len(items[0].Evidence) != 2 || items[1].Line != 11 || items[2].Line != 30 {
		t.Fatalf("queue: %+v", items)
	}
}
