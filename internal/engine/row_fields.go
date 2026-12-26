package engine

import "github.com/paintedwolf-ai/thinmint/internal/graph"

// A loop over several rows binds a representative element. Following it
// back through the entire list would credit every field with the check.
type rowFields struct {
	loop    *graph.Loop
	columns map[string][]*graph.Value
}

func (b *observer) indexRows(loops []*graph.Loop) {
	for _, l := range loops {
		item := l.Element
		if !l.Items || item == nil || item.Kind != "member" || len(item.Args) != 1 || item.Args[0] != l.Guard {
			continue
		}
		if b.rows == nil {
			b.rows = make(map[*graph.Value]*rowFields)
		}
		b.rows[item] = &rowFields{loop: l}
	}
}

// column validates a literal table once, charging the observation budget.
// Every row must provide the selected field exactly once.
func (b *observer) column(r *rowFields, name string) []*graph.Value {
	if r.loop == nil {
		return nil
	}
	list := r.loop.Guard
	if r.columns == nil {
		loop := r.loop
		r.loop = nil
		if b.open != nil || !loop.Closed || loop.Element.Mutated || list == nil || list.Kind != "collection" || list.Name != "list" || list.Mutated || list.Unknown {
			return nil
		}
		r.columns = make(map[string][]*graph.Value)
		for i, row := range list.Args {
			b.budget -= 1 + len(row.Args)
			if b.budget <= 0 || row.Kind != "collection" || row.Mutated || row.Unknown {
				return nil
			}
			for _, pair := range row.Args {
				key, value, ok := pair.NamedField()
				if !ok || len(r.columns[key]) > i {
					return nil
				}
				r.columns[key] = append(r.columns[key], value)
			}
		}
		r.loop = loop
	}
	values := r.columns[name]
	if len(values) != len(list.Args) {
		return nil
	}
	return values
}
