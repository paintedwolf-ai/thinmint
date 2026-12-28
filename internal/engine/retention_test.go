package engine

import (
	"errors"
	"fmt"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestFullFileChargesEvidenceAndVisits(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	const path = "test_x.py"
	tests := revision(1, "")
	f := fullScan{Report: newReport(plan.Digest), order: newCaseOrder(), visits: 1, live: &graphlower.Retention{Path: path, Limit: graph.FileLimit}}
	block := func(i int) error {
		rows := tests[i : i+1]
		return f.evaluateBlock(plan, Options{Diagnostics: true}, []graphlower.DeclarationRows{{Index: i, Tests: rows}}, rows)
	}
	if err := block(0); err != nil || f.visits != 0 {
		t.Fatalf("one operation: %d, %v", f.visits, err)
	}
	var stop *graphlower.FileRefusal
	if err := block(1); !errors.As(err, &stop) || stop.Path != path || stop.Limit != uint64(maxFileVisits) || stop.Unit != "visits" || stop.Reservation != 0 {
		t.Fatalf("new block reset visits: %v", err)
	}
	row := &f.slots[0][0]
	if len(row.group.Findings) != 1 || row.diagnostic == nil || row.group.trace == nil {
		t.Fatal("missing report evidence")
	}
	before := row.retained()
	trace := row.group.trace
	trace.Observations = append(trace.Observations, OperationObservation{Check: &graph.Span{}})
	if row.retained() <= before {
		t.Fatal("additional check site not charged")
	}
}
