// Package parity compares two thinmint JSON reports by stable finding identity
// without computing any score. It is a development aid, not a thinmint command.
package parity

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

// ExpectedSchema is the only report schema accepted by LoadReport and Compare.
const ExpectedSchema = "thinmint.report/v1"

// Entry identifies one finding in a report, preserving semantic fields,
// witness kind/value/assumptions, and replay scope while excluding source lines.
type Entry struct {
	ID          string `json:"id"`
	RuleID      string `json:"rule_id"`
	Surface     string `json:"surface"`
	Test        string `json:"test"`
	Path        string `json:"path"`
	Severity    string `json:"severity"`
	Claim       string `json:"claim,omitempty"`
	ReplayScope string `json:"replay_scope,omitempty"`
	WitnessType string `json:"witness_type,omitempty"`
	Witness     string `json:"witness,omitempty"`
	Assumptions string `json:"assumptions,omitempty"`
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
// provenance, observed scan limitations, scan degradation signals, and
// declaration resolution changes.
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
	TruncatedDelta   int `json:"truncated_delta,omitempty"`

	WarningsBefore   []string `json:"warnings_before,omitempty"`
	WarningsAfter    []string `json:"warnings_after,omitempty"`
	WarningsAdded    []string `json:"warnings_added,omitempty"`
	WarningsRemoved  []string `json:"warnings_removed,omitempty"`
	ParseLossBefore  []string `json:"parse_loss_before,omitempty"`
	ParseLossAfter   []string `json:"parse_loss_after,omitempty"`
	ParseLossAdded   []string `json:"parse_loss_added,omitempty"`
	ParseLossRemoved []string `json:"parse_loss_removed,omitempty"`

	ResolutionKnown     bool     `json:"resolution_known"`
	ObservedLimitations []string `json:"observed_limitations,omitempty"`
	Incomplete          bool     `json:"incomplete,omitempty"`
	IncompleteReasons   []string `json:"incomplete_reasons,omitempty"`

	Added            []Entry        `json:"added,omitempty"`
	Lost             []Entry        `json:"lost,omitempty"`
	Changed          []ChangedEntry `json:"changed,omitempty"`
	BecameUnresolved []string       `json:"became_unresolved,omitempty"`
	BecameResolved   []string       `json:"became_resolved,omitempty"`
}

// Empty reports whether before and after agree on all observed findings,
// counts, truncation/warning/parse-loss state, and declaration resolution state
// without scan degradation or missing diagnostics. Use CompleteParity vs
// PartialParity to distinguish clean scans from scans carrying observed limitations.
func (d Diff) Empty() bool {
	return !d.Incomplete &&
		len(d.Added) == 0 && len(d.Lost) == 0 && len(d.Changed) == 0 &&
		len(d.BecameUnresolved) == 0 && len(d.BecameResolved) == 0 &&
		d.UnresolvedDelta == 0 && d.TestsDelta == 0 && d.FilesDelta == 0 &&
		d.TruncatedDelta == 0 && len(d.WarningsRemoved) == 0 && len(d.ParseLossRemoved) == 0
}

// CompleteParity reports whether before and after agree completely with zero
// observed scan limitations (no truncation, warnings, or parse loss).
func (d Diff) CompleteParity() bool {
	return d.Empty() && len(d.ObservedLimitations) == 0
}

// PartialParity reports whether before and after agree over all observed data
// while carrying identical scan limitations (truncation, warnings, or parse loss).
func (d Diff) PartialParity() bool {
	return d.Empty() && len(d.ObservedLimitations) > 0
}

// Status returns one of "incomplete", "complete_parity", "partial_parity", or "diff".
func (d Diff) Status() string {
	switch {
	case d.Incomplete:
		return "incomplete"
	case d.CompleteParity():
		return "complete_parity"
	case d.PartialParity():
		return "partial_parity"
	default:
		return "diff"
	}
}

// DecodeReport decodes and validates a JSON report from raw bytes, failing closed
// on empty input, syntax errors, trailing data, missing required production fields,
// stripped/inconsistent groups, or duplicate finding IDs.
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

// ValidateReport checks that rep is a well-formed production thinmint report:
// expected schema, required metadata/maps, non-negative counts, non-nil groups
// consistent with run.after_filter, no null group entries, and unique non-empty
// finding IDs.
func ValidateReport(rep *engine.Report) error {
	if rep == nil {
		return fmt.Errorf("nil report")
	}
	if rep.Run.Schema != ExpectedSchema {
		return fmt.Errorf("invalid report schema %q (want %q)", rep.Run.Schema, ExpectedSchema)
	}
	if rep.Run.Version == "" {
		return fmt.Errorf("missing required run.version")
	}
	if rep.Run.OperatorVersion == "" {
		return fmt.Errorf("missing required run.operator_version")
	}
	if rep.Run.Source == "" {
		return fmt.Errorf("missing required run.source_digest")
	}
	if rep.Run.Catalog == "" {
		return fmt.Errorf("missing required run.catalog_digest")
	}
	if rep.Run.Frameworks == "" {
		return fmt.Errorf("missing required run.frameworks_digest")
	}
	if rep.Run.Languages == nil {
		return fmt.Errorf("missing required run.languages map")
	}
	if rep.Run.Before == nil {
		return fmt.Errorf("missing required run.before_filter map")
	}
	if rep.Run.After == nil {
		return fmt.Errorf("missing required run.after_filter map")
	}
	if rep.Groups == nil {
		return fmt.Errorf("missing required groups array")
	}
	if rep.Run.Files < 0 || rep.Run.Tests < 0 || rep.Run.Checks < 0 ||
		rep.Run.Skipped < 0 || rep.Run.Unresolved < 0 || rep.Run.Truncated < 0 {
		return fmt.Errorf("report contains negative run count")
	}

	groupBySev := map[string]int{}
	for i, g := range rep.Groups {
		if g == nil {
			return fmt.Errorf("groups[%d] is null", i)
		}
		if len(g.Findings) == 0 {
			return fmt.Errorf("groups[%d] (%s::%s) has missing or empty findings", i, g.Declaration.Path, g.Test)
		}
		groupBySev[g.Severity]++
	}
	afterTotal := 0
	for sev, want := range rep.Run.After {
		if want < 0 {
			return fmt.Errorf("run.after_filter[%q] is negative (%d)", sev, want)
		}
		afterTotal += want
		if got := groupBySev[sev]; got != want {
			return fmt.Errorf("groups count for severity %q (%d) does not match run.after_filter (%d)", sev, got, want)
		}
	}
	if len(rep.Groups) != afterTotal {
		return fmt.Errorf("groups count (%d) does not match run.after_filter total (%d)", len(rep.Groups), afterTotal)
	}

	_, err := indexEntries(rep)
	return err
}

// Compare matches findings by stable Finding.ID. Line-only shifts leave
// Finding.ID and semantic fields (including literal witness text, witness kind,
// assumptions, and replay scope) intact and are not reported as changed.
// Degraded or diagnostic-stripped scans are surfaced explicitly via
// Diff.Incomplete and cannot claim parity. Identical scans with pre-existing
// truncation, warnings, or parse loss report PartialParity() with visible
// ObservedLimitations.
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

	bHasDiag := hasDiagnostics(before)
	aHasDiag := hasDiagnostics(after)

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
		TruncatedDelta:   after.Run.Truncated - before.Run.Truncated,
		WarningsBefore:   sortedUnique(before.Run.Warnings),
		WarningsAfter:    sortedUnique(after.Run.Warnings),
		ParseLossBefore:  parseLossSet(before),
		ParseLossAfter:   parseLossSet(after),
		ResolutionKnown:  bHasDiag && aHasDiag,
	}
	d.WarningsAdded, d.WarningsRemoved = stringSetDiff(d.WarningsBefore, d.WarningsAfter)
	d.ParseLossAdded, d.ParseLossRemoved = stringSetDiff(d.ParseLossBefore, d.ParseLossAfter)

	// Record all observed scan limitations transparently, even when identical
	// across baseline and candidate.
	if before.Run.Truncated > 0 || after.Run.Truncated > 0 {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("truncated: baseline=%d candidate=%d", before.Run.Truncated, after.Run.Truncated))
	}
	if len(d.WarningsBefore) > 0 || len(d.WarningsAfter) > 0 {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("warnings: baseline=%d candidate=%d", len(d.WarningsBefore), len(d.WarningsAfter)))
	}
	if len(d.ParseLossBefore) > 0 || len(d.ParseLossAfter) > 0 {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("parse_loss: baseline=%d candidate=%d", len(d.ParseLossBefore), len(d.ParseLossAfter)))
	}

	// Flag scan degradation or missing/inconsistent diagnostic coverage as Incomplete.
	if !bHasDiag {
		d.IncompleteReasons = append(d.IncompleteReasons, "baseline report missing or inconsistent diagnostics; per-test resolution changes unknown")
	}
	if !aHasDiag {
		d.IncompleteReasons = append(d.IncompleteReasons, "candidate report missing or inconsistent diagnostics; per-test resolution changes unknown")
	}
	if after.Run.Truncated > before.Run.Truncated {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan truncated more than baseline (%d -> %d)", before.Run.Truncated, after.Run.Truncated))
	}
	if len(d.WarningsAdded) > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan introduced %d new warning(s)", len(d.WarningsAdded)))
	}
	if len(d.ParseLossAdded) > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate scan introduced %d new parse_loss declaration(s)", len(d.ParseLossAdded)))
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
		if be != ae {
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

	if d.ResolutionKnown {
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
	}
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

// SampleChangedEveryN returns every n-th changed entry per (ruleID, surface)
// bucket (n >= 1).
func SampleChangedEveryN(entries []ChangedEntry, n int) []ChangedEntry {
	if n <= 1 {
		return slices.Clone(entries)
	}
	counts := map[string]int{}
	var out []ChangedEntry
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
	for i, g := range rep.Groups {
		if g == nil {
			return nil, fmt.Errorf("groups[%d] is null", i)
		}
		for _, f := range g.Findings {
			if f.ID == "" {
				return nil, fmt.Errorf("finding with empty ID in %s::%s (rule %s)", g.Declaration.Path, g.Test, f.Rule.ID)
			}
			if prev, exists := out[f.ID]; exists {
				return nil, fmt.Errorf("duplicate finding ID %q (in %s::%s and %s::%s)", f.ID, prev.Path, prev.Test, g.Declaration.Path, g.Test)
			}
			witnessType := ""
			witness := ""
			assumptions := ""
			if f.Witness != nil {
				witnessType = f.Witness.Type
				witness = f.Witness.Value
				assumptions = f.Witness.Assumptions
			}
			out[f.ID] = Entry{
				ID:          f.ID,
				RuleID:      f.Rule.ID,
				Surface:     g.Language,
				Test:        g.Test,
				Path:        g.Declaration.Path,
				Severity:    f.Rule.Severity,
				Claim:       f.Rule.Claim,
				ReplayScope: f.ReplayScope,
				WitnessType: witnessType,
				Witness:     witness,
				Assumptions: assumptions,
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

func hasDiagnostics(rep *engine.Report) bool {
	if rep.DiagnosticsSummary == nil || rep.DiagnosticsSummary.Affected == nil {
		return false
	}
	unresCount := 0
	for _, a := range rep.DiagnosticsSummary.Affected {
		if a.Unresolved {
			unresCount++
		}
	}
	return unresCount == rep.Run.Unresolved
}

func unresolvedSet(rep *engine.Report) map[string]bool {
	out := map[string]bool{}
	if !hasDiagnostics(rep) {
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
	if !hasDiagnostics(rep) {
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
