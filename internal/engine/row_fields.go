package engine

import "github.com/paintedwolf-ai/thinmint/internal/graph"

// Only a local, uninterrupted loop can establish that every row was
// checked. A subtest may inherit the element without the enclosing loop.
type rowFields struct {
	loop    *graph.Loop
	checks  map[*graph.Check]bool
	columns map[string][]*graph.Value
}

func (b *observer) indexRows(loops []*graph.Loop) {
	for _, l := range loops {
		if l == nil || l.Guard == nil {
			continue
		}
		item := l.Element
		if !l.Closed || l.Interrupted || item == nil || !item.Representative || item.Mutated || item.Unknown || item.Killed {
			continue
		}
		if b.rows == nil {
			b.rows = make(map[*graph.Value]*rowFields)
		}
		b.rows[item] = &rowFields{loop: l}
	}
}

func (b *observer) column(item *graph.Value, name string, check *graph.Check) []*graph.Value {
	r := b.rows[item]
	if b.open != nil || r == nil {
		return nil
	}
	if r.columns == nil {
		b.budget -= len(r.loop.Checks)
		if b.budget <= 0 {
			return nil
		}
		r.columns = b.columns(r.loop.Guard)
		if r.columns == nil {
			delete(b.rows, item)
			return nil
		}
		r.checks = make(map[*graph.Check]bool, len(r.loop.Checks))
		for _, c := range r.loop.Checks {
			r.checks[c] = true
		}
	}
	values := r.columns[name]
	if !r.checks[check] || len(values) != len(r.loop.Guard.Args) {
		return nil
	}
	return values
}

// Validate the literal table once, charging the observation budget.
// A missing field permanently disqualifies its column.
func (b *observer) columns(list *graph.Value) map[string][]*graph.Value {
	if list.Kind != "collection" || list.Name != "list" || list.Mutated || list.Unknown || list.Killed {
		return nil
	}
	columns := make(map[string][]*graph.Value)
	last := make(map[string]int)
	for i, row := range list.Args {
		if row == nil || row.Kind != "collection" || row.Mutated || row.Unknown || row.Killed {
			return nil
		}
		b.budget -= 1 + len(row.Args)
		if b.budget <= 0 {
			return nil
		}
		for _, pair := range row.Args {
			key, value, ok := pair.NamedField()
			if !ok || last[key] == i+1 || pair.Mutated || pair.Unknown || pair.Killed {
				return nil
			}
			last[key] = i + 1
			columns[key] = append(columns[key], value)
		}
	}
	return columns
}
