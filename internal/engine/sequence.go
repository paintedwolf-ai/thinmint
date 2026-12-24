package engine

import (
	"encoding/json"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// ordered reports a literal whose items have an order.
func ordered(v *graph.Value) bool {
	return v.Kind == "collection" && (v.Name == "list" || v.Name == "tuple")
}

func sequenceItems(v *graph.Value) ([]answer, bool) {
	if v.Unknown || v.Killed || !ordered(v) || len(v.Args) == 0 || len(v.Args) > 64 {
		return nil, false
	}
	xs := make([]answer, 0, len(v.Args))
	for _, arg := range v.Args {
		x, ok := scalarInput(arg)
		if !ok || len(xs) > 0 && x.Kind != xs[0].Kind {
			return nil, false
		}
		xs = append(xs, x)
	}
	return xs, true
}

func sequencePasses(t *graph.Test, result *graph.Value, items []answer) query.Truth {
	out := query.True
	for _, check := range t.Checks {
		value, p, ok := lowerExact(check)
		if !ok || value.Unknown || value.Killed || len(check.Operands) != 2 {
			out = query.Unknown
			continue
		}
		var step query.Truth
		switch {
		case value == result:
			switch p.op {
			case "contains", "excludes":
				if len(items) > 0 && items[0].Kind != p.want.Kind {
					step = query.Unknown
				} else if slices.Contains(items, p.want) == (p.op == "contains") {
					step = query.True
				} else {
					step = query.False
				}
			case "length":
				if p.want == number(int64(len(items))) {
					step = query.True
				} else {
					step = query.False
				}
			default:
				step = query.Unknown
			}
		case graph.SizeOf(value) == result:
			step = p.eval(number(int64(len(items))))
		case value.IndexAccess && len(value.Args) == 2 && value.Args[0] == result:
			pos, ok := scalarInput(value.Args[1])
			if !ok || pos.Kind != "number" || pos.int() < 0 || pos.int() >= int64(len(items)) {
				step = query.Unknown
			} else {
				step = p.eval(items[pos.int()])
			}
		default:
			step = query.Unknown
		}
		if step == query.False {
			return query.False
		}
		if step == query.Unknown {
			out = query.Unknown
		}
	}
	return out
}

func sequenceWitness(items []answer) (answer, bool) {
	result := make([]any, 0, len(items))
	for _, x := range items {
		switch x.Kind {
		case "text":
			result = append(result, x.Raw)
		case "number":
			result = append(result, x.int())
		case "bool":
			result = append(result, x.Raw == "true")
		default:
			return answer{}, false
		}
	}
	data, err := json.Marshal(result)
	return answer{"sequence", string(data)}, err == nil && len(data) <= 4096
}
