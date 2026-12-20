// Package parity compares two thinmint JSON reports by stable finding identity
// without computing any score. It is a development aid, not a thinmint command.
package parity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

var witnessLineRe = regexp.MustCompile(`\bline \d+\b`)

func normalizeWitness(w string) string {
	return witnessLineRe.ReplaceAllString(w, "line <N>")
}

func entriesSemanticallyEqual(a, b Entry) bool {
	return a.ID == b.ID &&
		a.RuleID == b.RuleID &&
		a.Surface == b.Surface &&
		a.Test == b.Test &&
		a.Path == b.Path &&
		a.Severity == b.Severity &&
		a.Claim == b.Claim &&
		normalizeWitness(a.Witness) == normalizeWitness(b.Witness)
}

// ExpectedSchema is the only report schema accepted by LoadReport and Compare.
const ExpectedSchema = "thinmint.report/v1"

// Entry identifies one finding in a report.
type Entry struct {
	ID       string `json:"id"`
	RuleID   string `json:"rule_id"`
	Surface  string `json:"surface"`
	Test     string `json:"test"`
	Path     string `json:"path"`
	Severity string `json:"severity"`
	Claim    string `json:"claim,omitempty"`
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

// Diff summarizes every difference between two reports, including version/digest
// provenance, scan completeness signals, and declaration resolution changes.
type Diff struct {
	BaseVersion string `json:"base_version,omitempty"`
	CandVersion string `json:"cand_version,omitempty"`
	BaseCatalog string `json:"base_catalog,omitempty"`
	CandCatalog string `json:"cand_catalog,omitempty"`
	BaseSource  string `json:"base_source,omitempty"`
	CandSource  string `json:"cand_source,omitempty"`

	FilesBefore      int `json:"files_before"`
	FilesAfter       int `json:"files_after"`
	FilesDelta       int `json:"files_delta,omitempty"`
	TestsBefore      int `json:"tests_before"`
	TestsAfter       int `json:"tests_after"`
	TestsDelta       int `json:"tests_delta,omitempty"`
	UnresolvedBefore int `json:"unresolved_before"`
	UnresolvedAfter  int `json:"unresolved_after"`
	UnresolvedDelta  int `json:"unresolved_delta,omitempty"`
	TruncatedBefore  int `json:"truncated_before,omitempty"`
	TruncatedAfter   int `json:"truncated_after,omitempty"`

	WarningsBefore   []string `json:"warnings_before,omitempty"`
	WarningsAfter    []string `json:"warnings_after,omitempty"`
	WarningsAdded    []string `json:"warnings_added,omitempty"`
	WarningsRemoved  []string `json:"warnings_removed,omitempty"`
	ParseLossBefore  []string `json:"parse_loss_before,omitempty"`
	ParseLossAfter   []string `json:"parse_loss_after,omitempty"`
	ParseLossAdded   []string `json:"parse_loss_added,omitempty"`
	ParseLossRemoved []string `json:"parse_loss_removed,omitempty"`

	Incomplete        bool     `json:"incomplete,omitempty"`
	IncompleteReasons []string `json:"incomplete_reasons,omitempty"`

	Added            []Entry        `json:"added,omitempty"`
	Lost             []Entry        `json:"lost,omitempty"`
	Changed          []ChangedEntry `json:"changed,omitempty"`
	BecameUnresolved []string       `json:"became_unresolved,omitempty"`
	BecameResolved   []string       `json:"became_resolved,omitempty"`
}

// Empty reports whether before and after are both complete scans that agree on
// every finding, scan count, and declaration resolution state.
func (d Diff) Empty() bool {
	return !d.Incomplete &&
		len(d.Added) == 0 && len(d.Lost) == 0 && len(d.Changed) == 0 &&
		len(d.BecameUnresolved) == 0 && len(d.BecameResolved) == 0 &&
		d.UnresolvedDelta == 0 && d.TestsDelta == 0 && d.FilesDelta == 0
}

// DecodeReport decodes and validates a JSON report from raw bytes, failing closed
// on empty input, syntax errors, trailing data, missing/wrong schema, or duplicate
// finding IDs.
func DecodeReport(data []byte) (*engine.Report, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty report")
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("report JSON must be an object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var rep engine.Report
	if err := dec.Decode(&rep); err != nil {
		return nil, fmt.Errorf("decode report: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("decode report: trailing data after JSON object")
		}
		return nil, fmt.Errorf("decode report: trailing data: %w", err)
	}
	if err := ValidateReport(&rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// LoadReport reads a JSON report file, failing closed on read, decode, or
// structural validation error.
func LoadReport(path string) (*engine.Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read report %s: %w", path, err)
	}
	rep, err := DecodeReport(data)
	if err != nil {
		return nil, fmt.Errorf("report %s: %w", path, err)
	}
	return rep, nil
}

// ValidateReport checks that rep is a well-formed thinmint report with the
// expected schema, non-negative counts, and unique non-empty finding IDs.
func ValidateReport(rep *engine.Report) error {
	if rep == nil {
		return fmt.Errorf("nil report")
	}
	if rep.Run.Schema != ExpectedSchema {
		return fmt.Errorf("invalid report schema %q (want %q)", rep.Run.Schema, ExpectedSchema)
	}
	if rep.Run.Files < 0 || rep.Run.Tests < 0 || rep.Run.Checks < 0 ||
		rep.Run.Skipped < 0 || rep.Run.Unresolved < 0 || rep.Run.Truncated < 0 {
		return fmt.Errorf("report contains negative run count")
	}
	_, err := indexEntries(rep)
	return err
}

// Compare matches findings by stable Finding.ID. Line-only moves leave Finding.ID
// and semantic fields intact and are not reported as changed. Incomplete or
// degraded scans are surfaced explicitly via Diff.Incomplete and cannot report
// Empty() == true.
func Compare(before, after *engine.Report) (Diff, error) {
	if err := ValidateReport(before); err != nil {
		return Diff{}, fmt.Errorf("baseline report invalid: %w", err)
	}
	if err := ValidateReport(after); err != nil {
		return Diff{}, fmt.Errorf("candidate report invalid: %w", err)
	}

	bMap, err := indexEntries(before)
	if err != nil {
		return Diff{}, fmt.Errorf("baseline report: %w", err)
	}
	aMap, err := indexEntries(after)
	if err != nil {
		return Diff{}, fmt.Errorf("candidate report: %w", err)
	}

	d := Diff{
		BaseVersion:      before.Run.Version,
		CandVersion:      after.Run.Version,
		BaseCatalog:      before.Run.Catalog,
		CandCatalog:      after.Run.Catalog,
		BaseSource:       before.Run.Source,
		CandSource:       after.Run.Source,
		FilesBefore:      before.Run.Files,
		FilesAfter:       after.Run.Files,
		FilesDelta:       after.Run.Files - before.Run.Files,
		TestsBefore:      before.Run.Tests,
		TestsAfter:       after.Run.Tests,
		TestsDelta:       after.Run.Tests - before.Run.Tests,
		UnresolvedBefore: before.Run.Unresolved,
		UnresolvedAfter:  after.Run.Unresolved,
		UnresolvedDelta:  after.Run.Unresolved - before.Run.Unresolved,
		TruncatedBefore:  before.Run.Truncated,
		TruncatedAfter:   after.Run.Truncated,
		WarningsBefore:   sortedUnique(before.Run.Warnings),
		WarningsAfter:    sortedUnique(after.Run.Warnings),
		ParseLossBefore:  parseLossSet(before),
		ParseLossAfter:   parseLossSet(after),
	}
	d.WarningsAdded, d.WarningsRemoved = stringSetDiff(d.WarningsBefore, d.WarningsAfter)
	d.ParseLossAdded, d.ParseLossRemoved = stringSetDiff(d.ParseLossBefore, d.ParseLossAfter)

	if before.Run.Truncated > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("baseline scan truncated (%d)", before.Run.Truncated))
	}
	if after.Run.Truncated > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan truncated (%d)", after.Run.Truncated))
	}
	if len(d.WarningsBefore) > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("baseline scan has %d warning(s)", len(d.WarningsBefore)))
	}
	if len(d.WarningsAfter) > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan has %d warning(s)", len(d.WarningsAfter)))
	}
	if len(d.ParseLossBefore) > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("baseline scan has %d parse_loss declaration(s)", len(d.ParseLossBefore)))
	}
	if len(d.ParseLossAfter) > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan has %d parse_loss declaration(s)", len(d.ParseLossAfter)))
	}
	if before.Run.Files > 0 && after.Run.Files == 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan analyzed 0 files (baseline had %d)", before.Run.Files))
	}
	if after.Run.Files > 0 && before.Run.Files == 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("baseline scan analyzed 0 files (candidate had %d)", after.Run.Files))
	}
	if before.Run.Tests > 0 && after.Run.Tests == 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan analyzed 0 tests (baseline had %d)", before.Run.Tests))
	}
	if after.Run.Tests > 0 && before.Run.Tests == 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("baseline scan analyzed 0 tests (candidate had %d)", after.Run.Tests))
	}
	d.Incomplete = len(d.IncompleteReasons) > 0

	for id, ae := range aMap {
		be, ok := bMap[id]
		if !ok {
			d.Added = append(d.Added, ae)
			continue
		}
		if !entriesSemanticallyEqual(be, ae) {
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
		if a.Surface != b.Surface {
			return strings.Compare(a.Surface, b.Surface)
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

func indexEntries(rep *engine.Report) (map[string]Entry, error) {
	out := map[string]Entry{}
	for _, g := range rep.Groups {
		if g == nil {
			continue
		}
		for _, f := range g.Findings {
			if f.ID == "" {
				return nil, fmt.Errorf("finding with empty ID in %s::%s (rule %s)", g.Declaration.Path, g.Test, f.Rule.ID)
			}
			if prev, exists := out[f.ID]; exists {
				return nil, fmt.Errorf("duplicate finding ID %q (in %s::%s and %s::%s)", f.ID, prev.Path, prev.Test, g.Declaration.Path, g.Test)
			}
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
				Claim:    f.Rule.Claim,
				Witness:  witness,
			}
		}
	}
	return out, nil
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

func parseLossSet(rep *engine.Report) []string {
	if rep.DiagnosticsSummary == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range rep.DiagnosticsSummary.Affected {
		if a.Stage == "parse_loss" {
			key := a.Declaration.Path + "::" + a.Test
			if !seen[key] {
				seen[key] = true
				out = append(out, key)
			}
		}
	}
	slices.Sort(out)
	return out
}

func sortedUnique(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := slices.Clone(items)
	slices.Sort(out)
	return slices.Compact(out)
}

func stringSetDiff(before, after []string) (added, removed []string) {
	bSet := make(map[string]bool, len(before))
	for _, s := range before {
		bSet[s] = true
	}
	aSet := make(map[string]bool, len(after))
	for _, s := range after {
		aSet[s] = true
		if !bSet[s] {
			added = append(added, s)
		}
	}
	for _, s := range before {
		if !aSet[s] {
			removed = append(removed, s)
		}
	}
	slices.Sort(added)
	slices.Sort(removed)
	return added, removed
}
