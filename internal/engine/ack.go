package engine

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

const AckSchemaVersion = "thinmint.ack/v1"

// Acknowledgement records an operator-approved finding ID and its reason.
type Acknowledgement struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// AcknowledgedFinding pairs a suppressed finding with the operator's reason.
type AcknowledgedFinding struct {
	ID      string     `json:"id"`
	RuleID  string     `json:"rule_id"`
	Claim   string     `json:"claim,omitempty"`
	Test    string     `json:"test"`
	Span    graph.Span `json:"span,omitempty"`
	Reason  string     `json:"reason"`
	Finding *Finding   `json:"-"`
	Group   *Group     `json:"-"`
}

// DecodeAcknowledgements parses explicit operator-supplied YAML or JSON
// acknowledgement sources. Acknowledgements are never auto-loaded from a
// scanned checkout; callers load them from an explicit CLI path.
func DecodeAcknowledgements(sources []query.Source) (map[string]string, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	acks := map[string]string{}
	for _, src := range sources {
		doc, err := docload.Decode(docload.Source{Name: src.Name, Data: src.Data})
		if err != nil {
			return nil, err
		}
		if !doc.IsObject() {
			return nil, doc.Errorf("acknowledgement file must be a mapping")
		}
		schemaDoc, ok := doc.Field("schema")
		if !ok {
			return nil, doc.Errorf("missing schema")
		}
		schema, ok := schemaDoc.Text()
		if !ok || schema != AckSchemaVersion {
			return nil, schemaDoc.Errorf("expected schema %s", AckSchemaVersion)
		}
		listDoc, ok := doc.Field("acknowledged")
		if !ok || !listDoc.IsList() {
			return nil, doc.Errorf("missing acknowledged list")
		}
		for _, k := range doc.Keys() {
			if k != "schema" && k != "acknowledged" {
				v, _ := doc.Field(k)
				return nil, v.Errorf("unknown field %q", k)
			}
		}
		for _, item := range listDoc.Items() {
			if !item.IsObject() {
				return nil, item.Errorf("acknowledgement entry must be a mapping")
			}
			idDoc, ok := item.Field("id")
			if !ok {
				return nil, item.Errorf("missing id")
			}
			id, ok := idDoc.Text()
			if !ok || strings.TrimSpace(id) == "" {
				return nil, idDoc.Errorf("id must be non-empty text")
			}
			reasonDoc, ok := item.Field("reason")
			if !ok {
				return nil, item.Errorf("missing reason")
			}
			reason, ok := reasonDoc.Text()
			if !ok || strings.TrimSpace(reason) == "" {
				return nil, reasonDoc.Errorf("reason must be non-empty text")
			}
			for _, k := range item.Keys() {
				if k != "id" && k != "reason" {
					v, _ := item.Field(k)
					return nil, v.Errorf("unknown field %q", k)
				}
			}
			if _, dup := acks[id]; dup {
				return nil, idDoc.Errorf("duplicate acknowledgement for %q", id)
			}
			acks[id] = strings.TrimSpace(reason)
		}
	}
	return acks, nil
}

// ApplyAcknowledgements suppresses findings whose stable ID appears in acks.
// Stale acknowledgements are reported only when completeCoverage is true (full
// relevant scan without partial scope or unresolved coverage); added
// acknowledgements are reported only when baseAcks is non-nil (valid base
// comparison).
func (r *Report) ApplyAcknowledgements(acks map[string]string, baseAcks map[string]string, completeCoverage bool) {
	if r == nil || len(acks) == 0 {
		return
	}
	var ignored []string
	matched := map[string]bool{}
	kept := make([]*Group, 0, len(r.Groups))
	for _, g := range r.Groups {
		var remaining []Finding
		for i := range g.Findings {
			f := g.Findings[i]
			if reason, ok := acks[f.ID]; ok {
				matched[f.ID] = true
				if !g.acknowledged(acks, f.ID) {
					ignored = append(ignored, f.ID)
					remaining = append(remaining, f)
					continue
				}
				fCopy := f
				r.Acknowledged = append(r.Acknowledged, AcknowledgedFinding{
					ID:      f.ID,
					RuleID:  f.Rule.ID,
					Claim:   f.Rule.Claim,
					Test:    g.Test,
					Span:    f.Span,
					Reason:  reason,
					Finding: &fCopy,
					Group:   g,
				})
				if f.Rule.Claim == "cannot_fail" {
					r.Run.AcknowledgedCertain++
				}
				continue
			}
			remaining = append(remaining, f)
		}
		if len(remaining) > 0 {
			g.Findings = remaining
			g.Severity = ""
			for i := range remaining {
				g.Severity = higher(g.Severity, remaining[i].Rule.Severity)
			}
			kept = append(kept, g)
		}
	}
	if len(ignored) > 0 {
		slices.Sort(ignored)
		r.Run.AckWarning = "acknowledgements ignored because the row inputs lack stable identity: " + strings.Join(ignored, ", ")
		r.Run.Warnings = append(r.Run.Warnings, r.Run.AckWarning)
	}
	r.Groups = kept
	r.Run.Acknowledged = len(r.Acknowledged)

	for id, reason := range acks {
		if completeCoverage && !matched[id] {
			r.StaleAcknowledgements = append(r.StaleAcknowledgements, Acknowledgement{ID: id, Reason: reason})
		}
		if baseAcks != nil {
			if _, existed := baseAcks[id]; !existed {
				r.AddedAcknowledgements = append(r.AddedAcknowledgements, Acknowledgement{ID: id, Reason: reason})
			}
		}
	}
	slices.SortFunc(r.StaleAcknowledgements, func(a, b Acknowledgement) int {
		return strings.Compare(a.ID, b.ID)
	})
	slices.SortFunc(r.AddedAcknowledgements, func(a, b Acknowledgement) int {
		return strings.Compare(a.ID, b.ID)
	})
	r.Run.StaleAcknowledgements = len(r.StaleAcknowledgements)
}

func (g *Group) acknowledged(acks map[string]string, id string) bool {
	if g == nil || g.openRow {
		return false
	}
	_, ok := acks[id]
	return ok
}

func (g *Group) gates(rule *query.Rule) bool {
	return rule != nil && rule.Gate && rule.Claim == "cannot_fail" && !g.Incomplete && !g.AmbiguousBase
}

// GateFindings returns findings that fail an opt-in --gate check:
// rule declares gate: true, claim class is cannot_fail, finding is not
// acknowledged, it assumes nothing about what names mean, the owning
// declaration is complete (unresolved declarations
// never fail the gate even when independent local findings are reported), and
// under --changed BASE the declaration has a valid base pairing and the
// finding identity was absent at the base.
// When Scan computed the full-selection gate set prior to --limit truncation,
// that full set is returned so --limit cannot hide a gating finding.
func (r *Report) GateFindings(changedOnly bool) []Finding {
	if r == nil {
		return nil
	}
	if r.fullGatedSet {
		return slices.Clone(r.fullGated)
	}
	var out []Finding
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			if g.gates(&f.Rule) && len(f.Assumed) == 0 {
				if changedOnly && !r.IsNewFinding(g, f.ID) {
					continue
				}
				out = append(out, f)
			}
		}
	}
	return out
}

func unpairedChange(g *Group) bool {
	return g != nil && g.AmbiguousBase
}

// IsEditedDeclaration reports whether g was added, modified or moved since the base revision.
func IsEditedDeclaration(g *Group) bool {
	if g == nil {
		return false
	}
	switch g.Change {
	case "added", "modified", "moved":
		return true
	}
	return false
}

// IsNewFinding reports whether a finding ID was newly introduced relative to
// the base revision in --changed mode. Returns false for full scans, findings
// already present at the base and findings with an unknown base state.
func (r *Report) IsNewFinding(g *Group, id string) bool {
	if r == nil || r.Run.Base == "" || r.BaseUnknown(g, id) {
		return false
	}
	return !r.baseFindingIDs[id]
}

// BaseUnknown reports whether the base comparison could not establish if a
// finding existed before the change.
func (r *Report) BaseUnknown(g *Group, id string) bool {
	return r != nil && (unpairedChange(g) || r.unprovenNew[id])
}

func (r *Report) groupChangeTier(g *Group) int {
	if g == nil {
		return 2
	}
	for _, f := range g.Findings {
		if r.IsNewFinding(g, f.ID) {
			return 0
		}
	}
	if IsEditedDeclaration(g) || g.AmbiguousBase {
		return 1
	}
	return 2
}
