package engine

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// ordered reports a literal whose items have an order.
func ordered(v *graph.Value) bool {
	return v.Kind == "collection" && (v.Name == "list" || v.Name == "tuple")
}

func sequenceResultEstablished(v *graph.Value) bool {
	if v == nil || v.Origin == nil {
		return false
	}
	if graph.GoResult(v) == "slice" {
		return true
	}
	if r := v.Origin.Returned; r != nil && !r.Unknown && ordered(r) {
		return true
	}
	return false
}

// Build both an accepted reference and a distinct accepted replacement.
// Neither value is a prediction of the real implementation's output.
func sequenceReplacement(t *graph.Test, v *graph.Value) (answer, query.Truth) {
	if v.Kind != "call" || v.Unknown || v.Killed || v.Origin == nil || !sequenceResultEstablished(v) {
		return answer{}, query.Unknown
	}
	typ := graph.GoResult(v)
	if typ != "" && typ != "slice" || unconfigured(v.Origin) != query.True || effectFree(v.Origin) != query.True {
		return answer{}, query.Unknown
	}
	if t.Skipped || t.HasWrites || len(t.Checks) > 64 || len(t.Operations) > 65 || !jointPath(t) {
		return answer{}, query.Unknown
	}
	for _, op := range t.Operations {
		if op != v.Origin && (len(op.Results) != 1 || graph.SizeOf(op.Results[0]) != v) {
			return answer{}, query.Unknown
		}
	}
	if typ == "slice" && (len(v.Args) != 1 || !ordered(v.Args[0])) {
		if ans, ok := repeatedSlice(t, v); ok {
			return ans, query.True
		}
		return answer{}, query.Unknown
	}
	if len(v.Args) != 1 {
		return answer{}, query.Unknown
	}
	source, ok := sequenceItems(v.Args[0])
	if !ok || len(source) < 2 {
		return answer{}, query.Unknown
	}
	candidate := slices.Repeat(source[:1], len(source))
	if slices.Equal(source, candidate) || !hasSequenceConstraint(t, v) {
		return answer{}, query.Unknown
	}
	srcTruth := sequencePasses(t, v, source)
	if srcTruth != query.True {
		return answer{}, query.Unknown
	}
	candTruth := sequencePasses(t, v, candidate)
	if candTruth == query.False {
		return answer{}, query.False
	}
	if candTruth != query.True {
		return answer{}, query.Unknown
	}
	if ans, ok := sequenceWitness(candidate); ok {
		return ans, query.True
	}
	return answer{}, query.Unknown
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

func successfulSibling(c *graph.Check, v *graph.Value) bool {
	if c.Kind != "equal" || len(c.Operands) != 2 {
		return false
	}
	x, y := c.Operands[0], c.Operands[1]
	if x.Kind == "null" {
		x, y = y, x
	}
	return x.Kind == "slot" && x.Origin == v.Origin && graph.GoResult(x) == "error" && y.Kind == "null"
}

// An exact slice length fixes a count but places no constraints on
// identities. Repeating the zero value works for every Go element type.
func repeatedSlice(t *graph.Test, v *graph.Value) (answer, bool) {
	if graph.GoResult(v) != "slice" {
		return answer{}, false
	}
	var count int64
	for _, c := range t.Checks {
		if successfulSibling(c, v) {
			continue
		}
		x, p, ok := lower(c)
		if !ok || graph.SizeOf(x) != v || p.op != "equal" || p.want.Kind != "number" || p.want.int() < 2 || p.want.int() > 64 {
			return answer{}, false
		}
		if n, valid := scalarInput(c.Operands[1]); !valid || n != p.want {
			return answer{}, false
		}
		if count > 0 && count != p.want.int() {
			return answer{}, false
		}
		count = p.want.int()
	}
	if count == 0 {
		return answer{}, false
	}
	return answer{"sequence", fmt.Sprintf("repeat the element type's zero value %d times", count)}, true
}

func hasSequenceConstraint(t *graph.Test, result *graph.Value) bool {
	constrained := false
	isSeq := graph.GoResult(result) == "slice"
	for _, check := range t.Checks {
		if successfulSibling(check, result) {
			continue
		}
		value, p, ok := lower(check)
		if !ok || value.Unknown || value.Killed || len(check.Operands) != 2 {
			continue
		}
		switch {
		case value == result && (p.op == "contains" || p.op == "excludes" || p.op == "length"):
			constrained, isSeq = true, true
		case graph.SizeOf(value) == result:
			constrained, isSeq = true, true
		case value.ShapeKind == graph.IndexAccess && len(value.Args) == 2 && value.Args[0] == result:
			constrained, isSeq = true, true
		}
	}
	return constrained && isSeq
}

func sequencePasses(t *graph.Test, result *graph.Value, items []answer) query.Truth {
	out := query.True
	for _, check := range t.Checks {
		if successfulSibling(check, result) {
			continue
		}
		value, p, ok := lower(check)
		if !ok || value.Unknown || value.Killed || len(check.Operands) != 2 {
			out = query.Unknown
			continue
		}
		if p.want.Kind == "number" {
			if n, ok := scalarInput(check.Operands[1]); !ok || n != p.want {
				out = query.Unknown
				continue
			}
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
		case value.ShapeKind == graph.IndexAccess && len(value.Args) == 2 && value.Args[0] == result:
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
