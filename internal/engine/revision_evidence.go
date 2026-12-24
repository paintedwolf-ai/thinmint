package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A revision pair or a replayed value demonstrates an edit. Keep duplicate
// checks and distinguish removal from addition, independent of source order.
func (c *change) key() string {
	var parts []string
	for _, check := range c.removed {
		parts = append(parts, digest("removed", checkKey(check, false), check.Variant))
	}
	for _, check := range c.added {
		parts = append(parts, digest("added", checkKey(check, false), check.Variant))
	}
	slices.Sort(parts)
	return digest(parts...)
}

func (a *arena) revisionEvidence(f *Finding, m query.Match) string {
	c := a.comparison
	f.addSite(c.before.Span)
	var removed, added *graph.Check
	switch subject := m.Subject.Data.(type) {
	case *casePair:
		removed = a.matchedCheck(m.Proof, c.removed)
		added = a.matchedCheck(m.Proof, c.added)
	case *graph.Value:
		x, ok := literal(subject)
		if !ok || !slices.Contains(c.alternatives, subject) {
			return ""
		}
		f.Witness = &Witness{Type: x.Kind, Value: x.Raw, Validated: true, ValidatedValue: x.Raw, Assumptions: "Accepted by current checks and rejected by the base."}
		for _, check := range c.removed {
			if _, p, ok := lower(check); ok && p.eval(x) == query.False {
				removed = check
				break
			}
		}
		if len(c.added) == 1 {
			added = c.added[0]
		}
	default:
		return ""
	}
	if removed != nil {
		f.Evidence += ". Removed " + clip(removed.Expr)
		f.addSite(removed.Span)
	}
	if added != nil {
		f.Evidence += ". Added " + clip(added.Expr)
		f.addSite(added.Span)
	}
	return c.key()
}

func (a *arena) matchedCheck(proof []query.Step, checks []*graph.Check) *graph.Check {
	for _, step := range proof {
		if step.Op != "exists" || step.Truth != query.True || len(step.Args) != 1 {
			continue
		}
		if n := a.byID[step.Args[0]]; n != nil {
			if check, ok := n.Data.(*graph.Check); ok && slices.Contains(checks, check) {
				return check
			}
		}
	}
	return nil
}
