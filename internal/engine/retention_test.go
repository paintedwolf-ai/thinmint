package engine

import (
	"errors"
	"fmt"
	"strings"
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
	if err := block(1); !errors.As(err, &stop) || stop.Path != path || stop.Limit != uint64(maxFileVisits) || stop.Unit != "visits" || stop.Reservation != 0 || stop.FirstDefect != "" {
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

func TestFullFileRefusalKeepsFirstDefect(t *testing.T) {
	rules := fmt.Sprintf(callsTemplate, "fact: [pure, op]")
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(rules)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, prior := range []string{"", "broken setup"} {
		tests := revision(1, "in the graph")
		tests[1].Name = "broken\ncase"
		s := snapshot{read: func(path string, consume graphlower.Consumer) ([]*graph.Test, error) {
			live := &graphlower.Retention{Path: path, Limit: graph.FileLimit}
			if prior != "" {
				live.NoteDefect(prior)
			}
			if err := consume([]graphlower.DeclarationRows{{Tests: tests}}, live); err != nil {
				return nil, err
			}
			return nil, live.Keep(graph.FileLimit)
		}}
		report, _, err := s.fullFile("test_x.py", plan, Options{})
		var stop *graphlower.FileRefusal
		if report != nil || !errors.As(err, &stop) || stop.Limit != graph.FileLimit || strings.ContainsAny(err.Error(), "\r\n") {
			t.Fatalf("partial report or malformed refusal: %v %v", report, err)
		}
		if prior != "" && stop.FirstDefect != prior || prior == "" && !strings.Contains(stop.FirstDefect, tests[1].Name) {
			t.Fatalf("prior %q: got %q", prior, stop.FirstDefect)
		}
	}
}
