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
// evidence, recommendation, witness validation/kind/value/assumptions, and
// replay scope while excluding source lines.
type Entry struct {
	ID                    string `json:"id"`
	RuleID                string `json:"rule_id"`
	Surface               string `json:"surface"`
	Test                  string `json:"test"`
	Path                  string `json:"path"`
	GroupChange           string `json:"group_change,omitempty"`
	GroupIncomplete       bool   `json:"group_incomplete,omitempty"`
	GroupAmbiguousBase    bool   `json:"group_ambiguous_base,omitempty"`
	Severity              string `json:"severity"`
	Claim                 string `json:"claim,omitempty"`
	Gate                  bool   `json:"gate,omitempty"`
	Evidence              string `json:"evidence,omitempty"`
	Recommendation        string `json:"recommendation,omitempty"`
	RecommendedCheck      string `json:"recommended_check,omitempty"`
	AdviceVariant         string `json:"advice_variant,omitempty"`
	ReplayScope           string `json:"replay_scope,omitempty"`
	WitnessType           string `json:"witness_type,omitempty"`
	Witness               string `json:"witness,omitempty"`
	WitnessValidated      bool   `json:"witness_validated,omitempty"`
	WitnessValidatedValue string `json:"witness_validated_value,omitempty"`
	WitnessCause          string `json:"witness_cause,omitempty"`
	WitnessRejectingKind  string `json:"witness_rejecting_kind,omitempty"`
	WitnessGroundSite     string `json:"witness_ground_site,omitempty"`
	WitnessSecondSite     string `json:"witness_second_site,omitempty"`
	WitnessCallName       string `json:"witness_call_name,omitempty"`
	Assumptions           string `json:"assumptions,omitempty"`
}

// ChangedEntry records a finding with the same stable ID whose semantic fields changed.
type ChangedEntry struct {
	ID      string `json:"id"`
	RuleID  string `json:"rule_id"`
	Surface string `json:"surface"`
	Before  Entry  `json:"before"`
	After   Entry  `json:"after"`
}

// Provenance identifies the versions and digests of the compared reports.
type Provenance struct {
	BaseVersion string `json:"base_version,omitempty"`
	CandVersion string `json:"cand_version,omitempty"`
	BaseCatalog string `json:"base_catalog,omitempty"`
	CandCatalog string `json:"cand_catalog,omitempty"`
	BaseSource  string `json:"base_source,omitempty"`
	CandSource  string `json:"cand_source,omitempty"`
}

// ScanCounts holds core file, support-file, test, check, and resolution counts and deltas.
type ScanCounts struct {
	FilesBefore        int `json:"files_before"`
	FilesAfter         int `json:"files_after"`
	FilesDelta         int `json:"files_delta,omitempty"`
	SupportBefore      int `json:"support_before"`
	SupportAfter       int `json:"support_after"`
	SupportDelta       int `json:"support_delta,omitempty"`
	TestsBefore        int `json:"tests_before"`
	TestsAfter         int `json:"tests_after"`
	TestsDelta         int `json:"tests_delta,omitempty"`
	ChecksBefore       int `json:"checks_before"`
	ChecksAfter        int `json:"checks_after"`
	ChecksDelta        int `json:"checks_delta,omitempty"`
	SkippedBefore      int `json:"skipped_before,omitempty"`
	SkippedAfter       int `json:"skipped_after,omitempty"`
	SkippedDelta       int `json:"skipped_delta,omitempty"`
	UnrecognizedBefore int `json:"unrecognized_before,omitempty"`
	UnrecognizedAfter  int `json:"unrecognized_after,omitempty"`
	UnrecognizedDelta  int `json:"unrecognized_delta,omitempty"`
	UnresolvedBefore   int `json:"unresolved_before"`
	UnresolvedAfter    int `json:"unresolved_after"`
	UnresolvedDelta    int `json:"unresolved_delta,omitempty"`
	UnknownBefore      int `json:"unknown_before,omitempty"`
	UnknownAfter       int `json:"unknown_after,omitempty"`
	UnknownDelta       int `json:"unknown_delta,omitempty"`
}

// LimitAndGateCounts holds truncation, --limit omission, and acknowledgement counts.
type LimitAndGateCounts struct {
	TruncatedBefore             int `json:"truncated_before,omitempty"`
	TruncatedAfter              int `json:"truncated_after,omitempty"`
	TruncatedDelta              int `json:"truncated_delta,omitempty"`
	OmittedGroupsBefore         int `json:"omitted_groups_before,omitempty"`
	OmittedGroupsAfter          int `json:"omitted_groups_after,omitempty"`
	OmittedGroupsDelta          int `json:"omitted_groups_delta,omitempty"`
	AcknowledgedBefore          int `json:"acknowledged_before,omitempty"`
	AcknowledgedAfter           int `json:"acknowledged_after,omitempty"`
	AcknowledgedDelta           int `json:"acknowledged_delta,omitempty"`
	AcknowledgedCertainBefore   int `json:"acknowledged_cannot_fail_before,omitempty"`
	AcknowledgedCertainAfter    int `json:"acknowledged_cannot_fail_after,omitempty"`
	AcknowledgedCertainDelta    int `json:"acknowledged_cannot_fail_delta,omitempty"`
	StaleAcknowledgementsBefore int `json:"stale_acknowledgements_before,omitempty"`
	StaleAcknowledgementsAfter  int `json:"stale_acknowledgements_after,omitempty"`
	StaleAcknowledgementsDelta  int `json:"stale_acknowledgements_delta,omitempty"`
}

// DiagnosticsDiff holds warning, parse-loss, language, and unknown breakdown differences.
type DiagnosticsDiff struct {
	WarningsBefore        []string `json:"warnings_before,omitempty"`
	WarningsAfter         []string `json:"warnings_after,omitempty"`
	WarningsAdded         []string `json:"warnings_added,omitempty"`
	WarningsRemoved       []string `json:"warnings_removed,omitempty"`
	ParseLossBefore       []string `json:"parse_loss_before,omitempty"`
	ParseLossAfter        []string `json:"parse_loss_after,omitempty"`
	ParseLossAdded        []string `json:"parse_loss_added,omitempty"`
	ParseLossRemoved      []string `json:"parse_loss_removed,omitempty"`
	LanguagesChanged      []string `json:"languages_changed,omitempty"`
	UnknownExtentsChanged []string `json:"unknown_extents_changed,omitempty"`
	UnknownCausesChanged  []string `json:"unknown_causes_changed,omitempty"`
}

// Diff summarizes every difference between two reports, including version/digest
// provenance, observed scan limitations, scan degradation signals, and
// declaration resolution changes.
type Diff struct {
	Provenance
	ScanCounts
	LimitAndGateCounts
	DiagnosticsDiff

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
		d.SupportDelta == 0 &&
		d.ChecksDelta == 0 && d.SkippedDelta == 0 && d.UnrecognizedDelta == 0 &&
		d.UnknownDelta == 0 && d.TruncatedDelta == 0 && d.OmittedGroupsDelta == 0 &&
		d.AcknowledgedDelta == 0 && d.AcknowledgedCertainDelta == 0 &&
		d.StaleAcknowledgementsDelta == 0 &&
		len(d.WarningsAdded) == 0 && len(d.WarningsRemoved) == 0 &&
		len(d.ParseLossAdded) == 0 && len(d.ParseLossRemoved) == 0 &&
		len(d.LanguagesChanged) == 0 &&
		len(d.UnknownExtentsChanged) == 0 && len(d.UnknownCausesChanged) == 0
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
	if rep.Run.Files < 0 || rep.Run.Support < 0 || rep.Run.Tests < 0 || rep.Run.Checks < 0 ||
		rep.Run.Skipped < 0 || rep.Run.Unrecognized < 0 || rep.Run.Unresolved < 0 ||
		rep.Run.Unknown < 0 || rep.Run.Truncated < 0 || rep.Run.OmittedGroups < 0 ||
		rep.Run.Acknowledged < 0 || rep.Run.AcknowledgedCertain < 0 || rep.Run.StaleAcknowledgements < 0 {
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
		Provenance: Provenance{
			BaseVersion: before.Run.Version,
			CandVersion: after.Run.Version,
			BaseCatalog: before.Run.Catalog,
			CandCatalog: after.Run.Catalog,
			BaseSource:  before.Run.Source,
			CandSource:  after.Run.Source,
		},
		ScanCounts: ScanCounts{
			FilesBefore:        before.Run.Files,
			FilesAfter:         after.Run.Files,
			FilesDelta:         after.Run.Files - before.Run.Files,
			SupportBefore:      before.Run.Support,
			SupportAfter:       after.Run.Support,
			SupportDelta:       after.Run.Support - before.Run.Support,
			TestsBefore:        before.Run.Tests,
			TestsAfter:         after.Run.Tests,
			TestsDelta:         after.Run.Tests - before.Run.Tests,
			ChecksBefore:       before.Run.Checks,
			ChecksAfter:        after.Run.Checks,
			ChecksDelta:        after.Run.Checks - before.Run.Checks,
			SkippedBefore:      before.Run.Skipped,
			SkippedAfter:       after.Run.Skipped,
			SkippedDelta:       after.Run.Skipped - before.Run.Skipped,
			UnrecognizedBefore: before.Run.Unrecognized,
			UnrecognizedAfter:  after.Run.Unrecognized,
			UnrecognizedDelta:  after.Run.Unrecognized - before.Run.Unrecognized,
			UnresolvedBefore:   before.Run.Unresolved,
			UnresolvedAfter:    after.Run.Unresolved,
			UnresolvedDelta:    after.Run.Unresolved - before.Run.Unresolved,
			UnknownBefore:      before.Run.Unknown,
			UnknownAfter:       after.Run.Unknown,
			UnknownDelta:       after.Run.Unknown - before.Run.Unknown,
		},
		LimitAndGateCounts: LimitAndGateCounts{
			TruncatedBefore:             before.Run.Truncated,
			TruncatedAfter:              after.Run.Truncated,
			TruncatedDelta:              after.Run.Truncated - before.Run.Truncated,
			OmittedGroupsBefore:         before.Run.OmittedGroups,
			OmittedGroupsAfter:          after.Run.OmittedGroups,
			OmittedGroupsDelta:          after.Run.OmittedGroups - before.Run.OmittedGroups,
			AcknowledgedBefore:          before.Run.Acknowledged,
			AcknowledgedAfter:           after.Run.Acknowledged,
			AcknowledgedDelta:           after.Run.Acknowledged - before.Run.Acknowledged,
			AcknowledgedCertainBefore:   before.Run.AcknowledgedCertain,
			AcknowledgedCertainAfter:    after.Run.AcknowledgedCertain,
			AcknowledgedCertainDelta:    after.Run.AcknowledgedCertain - before.Run.AcknowledgedCertain,
			StaleAcknowledgementsBefore: before.Run.StaleAcknowledgements,
			StaleAcknowledgementsAfter:  after.Run.StaleAcknowledgements,
			StaleAcknowledgementsDelta:  after.Run.StaleAcknowledgements - before.Run.StaleAcknowledgements,
		},
		DiagnosticsDiff: DiagnosticsDiff{
			WarningsBefore:        sortedUnique(before.Run.Warnings),
			WarningsAfter:         sortedUnique(after.Run.Warnings),
			ParseLossBefore:       parseLossSet(before),
			ParseLossAfter:        parseLossSet(after),
			LanguagesChanged:      countMapDiff(before.Run.Languages, after.Run.Languages),
			UnknownExtentsChanged: countMapDiff(before.Run.Unknowns.Extents, after.Run.Unknowns.Extents),
			UnknownCausesChanged:  countMapDiff(before.Run.Unknowns.Causes, after.Run.Unknowns.Causes),
		},
		ResolutionKnown: bHasDiag && aHasDiag,
	}
	d.WarningsAdded, d.WarningsRemoved = stringSetDiff(d.WarningsBefore, d.WarningsAfter)
	d.ParseLossAdded, d.ParseLossRemoved = stringSetDiff(d.ParseLossBefore, d.ParseLossAfter)

	// Record all observed scan limitations transparently, even when identical
	// across baseline and candidate.
	if before.Run.Source != after.Run.Source {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("source_digest mismatch: baseline=%s candidate=%s", before.Run.Source, after.Run.Source))
	}
	if before.Run.Truncated > 0 || after.Run.Truncated > 0 {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("truncated: baseline=%d candidate=%d", before.Run.Truncated, after.Run.Truncated))
	}
	if before.Run.OmittedGroups > 0 || after.Run.OmittedGroups > 0 {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("omitted_groups: baseline=%d candidate=%d", before.Run.OmittedGroups, after.Run.OmittedGroups))
	}
	if len(d.WarningsBefore) > 0 || len(d.WarningsAfter) > 0 {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("warnings: baseline=%d candidate=%d", len(d.WarningsBefore), len(d.WarningsAfter)))
	}
	if len(d.ParseLossBefore) > 0 || len(d.ParseLossAfter) > 0 {
		d.ObservedLimitations = append(d.ObservedLimitations,
			fmt.Sprintf("parse_loss: baseline=%d candidate=%d", len(d.ParseLossBefore), len(d.ParseLossAfter)))
	}

	// Flag scan degradation, --limit truncation, or missing/inconsistent diagnostic coverage as Incomplete.
	if before.Run.OmittedGroups > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("baseline report truncated by --limit (%d omitted group(s))", before.Run.OmittedGroups))
	}
	if after.Run.OmittedGroups > 0 {
		d.IncompleteReasons = append(d.IncompleteReasons, fmt.Sprintf("candidate report truncated by --limit (%d omitted group(s))", after.Run.OmittedGroups))
	}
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
			var (
				witnessType, witness, witnessValidatedValue string
				witnessCause, witnessRejectingKind          string
				witnessGroundSite, witnessSecondSite        string
				witnessCallName, assumptions                string
				witnessValidated                            bool
			)
			if f.Witness != nil {
				witnessType = f.Witness.Type
				witness = f.Witness.Value
				witnessValidated = f.Witness.Validated
				witnessValidatedValue = f.Witness.ValidatedValue
				witnessCause = f.Witness.Cause
				witnessRejectingKind = f.Witness.RejectingKind
				witnessGroundSite = f.Witness.GroundSite
				witnessSecondSite = f.Witness.SecondSite
				witnessCallName = f.Witness.CallName
				assumptions = f.Witness.Assumptions
			}
			out[f.ID] = Entry{
				ID:                    f.ID,
				RuleID:                f.Rule.ID,
				Surface:               g.Language,
				Test:                  g.Test,
				Path:                  g.Declaration.Path,
				GroupChange:           g.Change,
				GroupIncomplete:       g.Incomplete,
				GroupAmbiguousBase:    g.AmbiguousBase,
				Severity:              f.Rule.Severity,
				Claim:                 f.Rule.Claim,
				Gate:                  f.Rule.Gate,
				Evidence:              f.Evidence,
				Recommendation:        f.Recommendation,
				RecommendedCheck:      f.RecommendedCheck,
				AdviceVariant:         f.AdviceVariant,
				ReplayScope:           f.ReplayScope,
				WitnessType:           witnessType,
				Witness:               witness,
				WitnessValidated:      witnessValidated,
				WitnessValidatedValue: witnessValidatedValue,
				WitnessCause:          witnessCause,
				WitnessRejectingKind:  witnessRejectingKind,
				WitnessGroundSite:     witnessGroundSite,
				WitnessSecondSite:     witnessSecondSite,
				WitnessCallName:       witnessCallName,
				Assumptions:           assumptions,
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

func countMapDiff(before, after map[string]int) []string {
	keys := map[string]bool{}
	for k := range before {
		keys[k] = true
	}
	for k := range after {
		keys[k] = true
	}
	var sorted []string
	for k := range keys {
		if before[k] != after[k] {
			sorted = append(sorted, k)
		}
	}
	slices.Sort(sorted)
	var out []string
	for _, k := range sorted {
		out = append(out, fmt.Sprintf("%s: %d -> %d", k, before[k], after[k]))
	}
	return out
}
