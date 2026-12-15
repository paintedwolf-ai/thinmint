package engine

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

// Build both an accepted reference and a distinct accepted replacement.
// Neither value is a prediction of the real implementation's output.
func sequenceReplacement(t *graph.Test, v *graph.Value, mode string) (answer, bool) {
	if v.Kind != "call" || v.Unknown || v.Killed || v.Origin == nil || v.Type != "" && v.Type != "collection" {
		return answer{}, false
	}
	typ := graph.GoResult(v)
	if typ != "" && typ != "slice" || v.Origin.Configuration != nil || len(v.Origin.Effects) > 0 {
		return answer{}, false
	}
	if t.Skipped || t.HasWrites || len(t.Checks) > 64 || len(t.Operations) > 65 || !jointPath(t) {
		return answer{}, false
	}
	for _, op := range t.Operations {
		if op != v.Origin && (len(op.Results) != 1 || graph.SizeOf(op.Results[0]) != v) {
			return answer{}, false
		}
	}
	if mode == "duplicate" && typ == "slice" && (len(v.Args) != 1 || v.Args[0].ShapeKind != graph.SequenceLiteral) {
		return repeatedSlice(t, v)
	}
	if len(v.Args) < 1 || len(v.Args) > 2 {
		return answer{}, false
	}
	source, ok := sequenceItems(v.Args[0])
	if !ok {
		return answer{}, false
	}
	var candidate []answer
	if mode == "discard_previous" {
		if len(v.Args) != 2 {
			return answer{}, false
		}
		right, ok := sequenceItems(v.Args[1])
		if !ok || source[0].Kind != right[0].Kind || !slices.ContainsFunc(source, func(x answer) bool { return !slices.Contains(right, x) }) {
			return answer{}, false
		}
		candidate = right
		source = append(source, right...)
	} else {
		if len(v.Args) != 1 || len(source) < 2 {
			return answer{}, false
		}
		switch mode {
		case "first_only":
			candidate = source[:1]
		case "empty":
			candidate = []answer{}
		case "duplicate":
			candidate = slices.Repeat(source[:1], len(source))
		case "reversed":
			candidate = slices.Clone(source)
			slices.Reverse(candidate)
		default:
			return answer{}, false
		}
	}
	if slices.Equal(source, candidate) || !sequencePasses(t, v, source) || !sequencePasses(t, v, candidate) {
		return answer{}, false
	}
	return sequenceWitness(candidate)
}

func sequenceItems(v *graph.Value) ([]answer, bool) {
	if v.Unknown || v.Killed || v.ShapeKind != graph.SequenceLiteral || len(v.Args) == 0 || len(v.Args) > 64 {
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

func sequencePasses(t *graph.Test, result *graph.Value, items []answer) bool {
	for _, check := range t.Checks {
		if successfulSibling(check, result) {
			continue
		}
		value, p, ok := lower(check)
		if !ok || value.Unknown || value.Killed || len(check.Operands) != 2 {
			return false
		}
		if p.want.Kind == "number" {
			if n, ok := scalarInput(check.Operands[1]); !ok || n != p.want {
				return false
			}
		}
		switch {
		case value == result:
			switch p.op {
			case "contains", "excludes":
				if len(items) > 0 && items[0].Kind != p.want.Kind || slices.Contains(items, p.want) != (p.op == "contains") {
					return false
				}
			case "length":
				if p.want != number(int64(len(items))) {
					return false
				}
			default:
				return false
			}
		case graph.SizeOf(value) == result:
			if p.eval(number(int64(len(items)))) != query.True {
				return false
			}
		case value.ShapeKind == graph.IndexAccess && len(value.Args) == 2 && value.Args[0] == result:
			pos, ok := scalarInput(value.Args[1])
			if !ok || pos.Kind != "number" || pos.int() < 0 || pos.int() >= int64(len(items)) || p.eval(items[pos.int()]) != query.True {
				return false
			}
		default:
			return false
		}
	}
	return true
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
