package engine

import (
	"fmt"
	"strings"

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
	ID     string `json:"id"`
	RuleID string `json:"rule_id"`
	Test   string `json:"test"`
	Reason string `json:"reason"`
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
		doc, err := query.Decode(src)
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

// ApplyAcknowledgements suppresses findings whose stable ID appears in acks,
// recording each suppressed entry on the report.
func (r *Report) ApplyAcknowledgements(acks map[string]string) {
	if r == nil || len(acks) == 0 {
		return
	}
	kept := make([]*Group, 0, len(r.Groups))
	for _, g := range r.Groups {
		var remaining []Finding
		for _, f := range g.Findings {
			if reason, ok := acks[f.ID]; ok {
				r.Acknowledged = append(r.Acknowledged, AcknowledgedFinding{
					ID:     f.ID,
					RuleID: f.Rule.ID,
					Test:   g.Test,
					Reason: reason,
				})
				continue
			}
			remaining = append(remaining, f)
		}
		if len(remaining) > 0 {
			g.Findings = remaining
			kept = append(kept, g)
		}
	}
	r.Groups = kept
	r.Run.Acknowledged = len(r.Acknowledged)
}

// GateFindings returns findings that fail an opt-in --gate check: unacknowledged
// cannot_fail findings (in --changed mode, only new findings).
func (r *Report) GateFindings(changedOnly bool) []Finding {
	if r == nil {
		return nil
	}
	var out []Finding
	for _, g := range r.Groups {
		if changedOnly && g.Change != "" && g.Change != "new" {
			continue
		}
		for _, f := range g.Findings {
			if f.Rule.Claim == "cannot_fail" && f.Rule.Severity == "high" {
				out = append(out, f)
			}
		}
	}
	return out
}

// FormatAckSummary formats a short summary line when acknowledgements are active.
func FormatAckSummary(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", %d acknowledged", n)
}
