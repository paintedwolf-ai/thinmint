package engine

import "github.com/paintedwolf-ai/thin/internal/graph"

// A review groups explanations for display only. Machine reports and explain
// retain every finding, including its own proof, span, priority and ID.
type Review struct {
	Finding
	Additional []Finding
}

func (g *Group) Reviews() []Review {
	type key struct {
		binding, scope, risk, severity string
		observation                    bool
	}
	index := map[key]int{}
	var rows []Review
	for _, f := range g.Findings {
		k := key{f.Binding, f.Rule.Scope, f.Rule.Risk, f.Rule.Severity, f.Rule.Observation}
		if i, ok := index[k]; ok && k.binding != "" && k.risk != "" {
			r := &rows[i]
			if r.Rule.Witness == "source_span" && f.Rule.Witness == "typed_value" {
				r.Finding, f = f, r.Finding
			}
			r.Additional = append(r.Additional, f)
			continue
		}
		index[k] = len(rows)
		rows = append(rows, Review{Finding: f})
	}
	return rows
}

func (a *arena) binding(data any) string {
	var v *graph.Value
	switch x := data.(type) {
	case *graph.Value:
		v = x
	case *graph.Check:
		if len(x.Controls) > 0 || len(x.Operands) == 0 {
			return ""
		}
		v = x.Operands[0]
	case *loss:
		v = x.after[0].result
	case *constraintObservation:
		if x.result == nil {
			if n := a.nodes[x.operation]; n != nil {
				return n.ID
			}
			return ""
		}
		v = x.result
	case *observation:
		v = x.result
	}
	if v == nil || v.Killed || v.Unknown {
		return ""
	}
	if n := a.nodes[v]; n != nil {
		return n.ID
	}
	return ""
}
