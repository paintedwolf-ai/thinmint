// Package parity compares two thinmint JSON reports by stable finding identity
// without computing any score. It is a development aid, not a thinmint command.
package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// Entry identifies one finding in a report.
type Entry struct {
	ID       string `json:"id"`
	RuleID   string `json:"rule_id"`
	Surface  string `json:"surface"`
	Test     string `json:"test"`
	Path     string `json:"path"`
	Severity string `json:"severity"`
	Witness  string `json:"witness,omitempty"`
}

// ChangedEntry records a finding with the same stable ID whose semantic fields changed.
type ChangedEntry struct {
	ID      string `json:"id"`
	RuleID  string `json:"rule_id"`
	Surface string `json:"surface"`
	Before  Entry  `json:"before"`
	After   Entry  `json:"after"`
}

// Diff summarizes every difference between two reports.
type Diff struct {
	Added            []Entry        `json:"added,omitempty"`
	Lost             []Entry        `json:"lost,omitempty"`
	Changed          []ChangedEntry `json:"changed,omitempty"`
	BecameUnresolved []string       `json:"became_unresolved,omitempty"`
	BecameResolved   []string       `json:"became_resolved,omitempty"`
}

// Empty reports whether before and after agree on every finding and resolution state.
func (d Diff) Empty() bool {
	return len(d.Added) == 0 && len(d.Lost) == 0 && len(d.Changed) == 0 &&
		len(d.BecameUnresolved) == 0 && len(d.BecameResolved) == 0
}

// LoadReport reads a JSON report file, failing closed on read or decode error.
func LoadReport(path string) (*engine.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read report %s: %w", path, err)
	}
	var rep engine.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("decode report %s: %w", path, err)
	}
	return &rep, nil
}

// Compare matches findings by stable Finding.ID. Line-only moves leave Finding.ID
// and semantic fields intact and are not reported as changed.
func Compare(before, after *engine.Report) (Diff, error) {
	if before == nil || after == nil {
		return Diff{}, fmt.Errorf("cannot compare nil report")
	}
	var d Diff
	bMap := indexEntries(before)
	aMap := indexEntries(after)

	for id, ae := range aMap {
		be, ok := bMap[id]
		if !ok {
			d.Added = append(d.Added, ae)
			continue
		}
		if be.RuleID != ae.RuleID || be.Severity != ae.Severity || be.Witness != ae.Witness {
			d.Changed = append(d.Changed, ChangedEntry{
				ID:      id,
				RuleID:  ae.RuleID,
				Surface: ae.Surface,
				Before:  be,
				After:   ae,
			})
		}
	}
	for id, be := range bMap {
		if _, ok := aMap[id]; !ok {
			d.Lost = append(d.Lost, be)
		}
	}

	sortEntries(d.Added)
	sortEntries(d.Lost)
	slices.SortFunc(d.Changed, func(a, b ChangedEntry) int {
		if a.RuleID != b.RuleID {
			return strings.Compare(a.RuleID, b.RuleID)
		}
		return strings.Compare(a.ID, b.ID)
	})

	bUnres := unresolvedSet(before)
	aUnres := unresolvedSet(after)
	for decl := range aUnres {
		if !bUnres[decl] {
			d.BecameUnresolved = append(d.BecameUnresolved, decl)
		}
	}
	for decl := range bUnres {
		if !aUnres[decl] {
			d.BecameResolved = append(d.BecameResolved, decl)
		}
	}
	slices.Sort(d.BecameUnresolved)
	slices.Sort(d.BecameResolved)
	return d, nil
}

// SampleEveryN returns every n-th entry per (ruleID, surface) bucket (n >= 1).
func SampleEveryN(entries []Entry, n int) []Entry {
	if n <= 1 {
		return slices.Clone(entries)
	}
	counts := map[string]int{}
	var out []Entry
	for _, e := range entries {
		key := e.RuleID + "\x00" + e.Surface
		if counts[key]%n == 0 {
			out = append(out, e)
		}
		counts[key]++
	}
	return out
}

func indexEntries(rep *engine.Report) map[string]Entry {
	out := map[string]Entry{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			witness := ""
			if f.Witness != nil {
				witness = f.Witness.Value
			}
			out[f.ID] = Entry{
				ID:       f.ID,
				RuleID:   f.Rule.ID,
				Surface:  g.Language,
				Test:     g.Test,
				Path:     g.Declaration.Path,
				Severity: f.Rule.Severity,
				Witness:  witness,
			}
		}
	}
	return out
}

func sortEntries(entries []Entry) {
	slices.SortFunc(entries, func(a, b Entry) int {
		if a.RuleID != b.RuleID {
			return strings.Compare(a.RuleID, b.RuleID)
		}
		if a.Surface != b.Surface {
			return strings.Compare(a.Surface, b.Surface)
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func unresolvedSet(rep *engine.Report) map[string]bool {
	out := map[string]bool{}
	if rep.DiagnosticsSummary == nil {
		return out
	}
	for _, a := range rep.DiagnosticsSummary.Affected {
		if a.Unresolved {
			out[a.Declaration.Path+"::"+a.Test] = true
		}
	}
	return out
}
