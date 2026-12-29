package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A revision pair or a replayed value demonstrates an edit. Keep duplicate
// checks and distinguish removal from addition, independent of source order.
func (c *change) key() string {
	if c.keys == nil {
		return digest("revision", string(c.before.DeclarationHash[:]), string(c.after.DeclarationHash[:]))
	}
	var parts []string
	for _, check := range c.removed {
		parts = append(parts, digest("removed", c.keys[check]))
	}
	for _, check := range c.added {
		parts = append(parts, digest("added", c.keys[check]))
	}
	slices.Sort(parts)
	return digest(parts...)
}

func (a *arena) revisionEvidence(f *Finding, m query.Match) (string, []*graph.Value) {
	c := a.comparison
	f.addSite(c.before.Span)
	var removed, added *graph.Check
	var route *graph.Path
	switch subject := m.Subject.Data.(type) {
	case *casePair:
		if bypass := proofItem(a, m.Proof, "checks_nothing_on", c.after, c.after.Paths); bypass != nil {
			route = bypass
			pair := f.Evidence
			f.addPath(bypass, c.after.Span, bypass, nil)
			f.addSite(c.after.Span)
			if pair != "" && f.Evidence != "" {
				f.Evidence = pair + ": " + f.Evidence
			} else if pair != "" {
				f.Evidence = pair
			}
		} else {
			route = proofItem(a, m.Proof, "exists", nil, c.after.Paths)
		}
		removed = proofItem(a, m.Proof, "exists", nil, c.removed)
		added = proofItem(a, m.Proof, "exists", nil, c.added)
	case *graph.Value:
		x, ok := literal(subject)
		if !ok || !slices.Contains(c.alternatives, subject) {
			return "", nil
		}
		f.Witness = &Witness{Type: x.Kind, Value: x.Raw, Validated: true, ValidatedValue: x.Raw, Assumptions: "Accepted by current checks and rejected by the base."}
		for _, check := range c.removed {
			if _, p, ok := revisionConstraint(check); ok && p.eval(x) == query.False {
				removed = check
				break
			}
		}
		if len(c.added) == 1 {
			added = c.added[0]
		}
	default:
		return "", nil
	}
	if removed != nil {
		f.Evidence += ". Removed " + clip(removed.Expr)
		f.addSite(removed.Span)
	}
	if added != nil {
		f.Evidence += ". Added " + clip(added.Expr)
		f.addSite(added.Span)
	}
	if route != nil {
		if route.GuardIncomplete {
			return digest(c.key(), string(c.after.DeclarationHash[:])), nil
		}
		return digest(c.key(), bindingKey(route, *f, c.after.Path)), subjectInputs(route)
	}
	return c.key(), nil
}

func proofItem[T any](a *arena, proof []query.Step, op string, owner any, choices []*T) *T {
	arg, wantArgs := 0, 1
	if owner != nil {
		arg, wantArgs = 1, 2
	}
	for _, step := range proof {
		if step.Op != op || step.Truth != query.True || len(step.Args) != wantArgs {
			continue
		}
		if owner != nil {
			if n := a.byID[step.Args[0]]; n == nil || n.Data != owner {
				continue
			}
		}
		if n := a.byID[step.Args[arg]]; n != nil {
			if item, ok := n.Data.(*T); ok && slices.Contains(choices, item) {
				return item
			}
		}
	}
	return nil
}
