package engine

import "github.com/paintedwolf-ai/thinmint/internal/graph"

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
	// A typed replacement explains what still passes even if the loop
	// runs. Attach a bypass only for that same loop and priority.
	leaders := map[string]*Review{}
	for i := range rows {
		row := &rows[i]
		if row.ReplayScope != "" && len(row.loopKeys) == 1 {
			leaders[row.loopKeys[0]] = row
		}
	}
	if len(leaders) == 0 {
		return rows
	}
	hidden := make([]bool, len(rows))
	for i, row := range rows {
		if row.ReplayScope != "" || row.Rule.Witness != "feasible_path" || len(row.loopKeys) != 1 {
			continue
		}
		if primary := leaders[row.loopKeys[0]]; primary != nil && primary.Rule.Severity == row.Rule.Severity && primary.Rule.Observation == row.Rule.Observation {
			primary.Additional = append(primary.Additional, row.Finding)
			hidden[i] = true
		}
	}
	var kept []Review
	for i, row := range rows {
		if !hidden[i] {
			kept = append(kept, row)
		}
	}
	return kept
}

func (a *arena) binding(data any) string {
	if v := boundValue(data); v != nil {
		if n := a.nodes[v]; n != nil {
			return n.ID
		}
		return ""
	}
	if x, ok := data.(*constraintObservation); ok && x.result == nil {
		if n := a.nodes[x.operation]; n != nil {
			return n.ID
		}
	}
	return ""
}

// bindingKey identifies the bound value across revisions by the identity
// sameSubject compares: kind, operation and inputs, and the resolved target.
// Node IDs are local to one analysis and shift when a declaration changes.
func bindingKey(data any) string {
	if v := boundValue(data); v != nil {
		if k := v.Key(); len(k) <= 4096 {
			name, target := "", ""
			if v.Origin != nil {
				name, target = v.Origin.Name, targetPath(v.Origin)
			}
			return digest("value", v.Kind, k, name, target)
		}
		return ""
	}
	if x, ok := data.(*constraintObservation); ok && x.result == nil && x.operation != nil {
		return digest("operation", x.operation.Name, targetPath(x.operation))
	}
	return ""
}

func boundValue(data any) *graph.Value {
	var v *graph.Value
	switch x := data.(type) {
	case *graph.Value:
		v = x
	case *graph.Check:
		if len(x.Controls) > 0 || len(x.Operands) == 0 {
			return nil
		}
		v = x.Operands[0]
	case *loss:
		v = x.after[0].result
	case *constraintObservation:
		v = x.result
	case *observation:
		v = x.result
	}
	if v == nil || v.Killed || v.Unknown {
		return nil
	}
	return v
}
