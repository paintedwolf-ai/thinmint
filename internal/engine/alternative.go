package engine

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A single alternative can differ from a known return. Otherwise two different accepted
// answers show that the checks leave a choice, without naming either as wrong.
type admitted struct {
	first, second answer
	lengthsOnly   bool
}

// Returned describes only the first result of an operation. A slot
// shares the operation but has its own declaration and type.
func firstResult(v *graph.Value) bool {
	return v.Origin != nil && len(v.Origin.Results) > 0 && v.Origin.Results[0] == v
}

func flexibleResult(v *graph.Value) bool {
	if v.Cardinality != nil && v.Cardinality.Sequence.Fixed {
		return false
	}
	op := v.Origin
	return op == nil || firstResult(v) && (len(op.ResultTypes) == 0 || op.ResultTypes[0] == "slice")
}

func (d domain) returned() *graph.Value {
	v := d.subject
	if v.Origin != nil {
		if !firstResult(v) {
			return nil
		}
		v = v.Origin.Returned
	}
	if v == nil || v.Unknown || v.Mutated || v.Killed || len(v.Args) > maxReplayCandidateLen {
		return nil
	}
	return v
}

// A uniform fill differs from a sequence if it differs at one known
// position. Other positions need only admit the same scalar kind.
func sequenceFills(v *graph.Value) (fills [2]string, grounded, differs bool) {
	fills = [2]string{`""`, `"a"`}
	fromItems := false
	// A comprehension passing items through preserves their kind, but
	// need not preserve every value of the input.
	if v != nil && v.Kind == "comprehension" && len(v.Args) == 2 {
		over, each := v.Args[0], v.Args[1]
		if each != nil && each.Kind == "member" && each.Name == "" && !each.Unknown && !each.IndexAccess && len(each.Args) == 1 && each.Args[0] == over && over != nil && ordered(over) && len(over.Args) <= maxReplayCandidateLen {
			v = over
			fromItems = true
		}
	}
	if v == nil || v.Unknown || v.Mutated || v.Killed || v.Kind != "collection" || len(v.Args) == 0 || v.Name == "set" || v.Name == "map" {
		return fills, false, false
	}
	kind := concreteValueType(v.Args[0])
	var item answer
	for _, arg := range v.Args {
		if kind != concreteValueType(arg) {
			return fills, false, false
		}
		if x, ok := scalarInput(arg); ok {
			item = x
		}
	}
	switch kind {
	case "number":
		fills = [2]string{"0", "1"}
	case "bool":
		fills = [2]string{"false", "true"}
	case "text":
	default:
		return fills, false, false
	}
	if item.Kind == "" || fromItems {
		return fills, true, false
	}
	if kind == "text" && item.Raw == "" || kind != "text" && item.Raw == fills[0] {
		fills[0], fills[1] = fills[1], fills[0]
	}
	// Only this fill refutes the known position.
	fills[1] = ""
	return fills, true, true
}

func (d domain) admitDistinct() (admitted, bool) {
	returned := d.returned()
	original, known := scalarInput(returned)
	fills := [2]string{"a", "b"}
	grounded, differs := true, false
	if d.kind == "collection" {
		// A declared sequence can have a fixed size. Only a slice is
		// known to permit changing the length in a replacement.
		if !flexibleResult(d.subject) {
			return admitted{}, false
		}
		fills, grounded, differs = sequenceFills(returned)
	}
	var first answer
	for _, cand := range d.candidates(fills) {
		if d.replay(cand) != query.True {
			continue
		}
		if known && original.Kind == d.kind {
			if !answersEqual(cand, original) {
				return admitted{first: cand}, true
			}
			continue
		}
		if differs {
			return admitted{first: cand}, true
		}
		if first.Kind == "" {
			first = cand
			continue
		}
		if !answersEqual(cand, first) {
			return admitted{first: first, second: cand, lengthsOnly: !grounded}, true
		}
	}
	return admitted{}, false
}

func (p admitted) lengths() (int, int) {
	a, _ := decodeCollectionElements(p.first.Raw)
	b, _ := decodeCollectionElements(p.second.Raw)
	return len(a), len(b)
}

func (p admitted) witness() *Witness {
	label := "admitted values"
	if p.lengthsOnly {
		label = "admitted lengths"
		a, b := p.lengths()
		p.first = answer{"length", strconv.Itoa(a)}
		p.second = answer{"length", strconv.Itoa(b)}
	}
	display := func(x answer) string {
		if x.Kind == "text" {
			return strconv.Quote(x.Raw)
		}
		return x.Raw
	}
	raw, _ := json.Marshal([2]answer{p.first, p.second})
	return &Witness{
		Type: "observation_pair", Validated: true, ValidatedValue: string(raw),
		Value:       label + " " + display(p.first) + " and " + display(p.second),
		Assumptions: "Both possibilities satisfy the modeled checks and uses. At least one differs from the result.",
	}
}

func (d domain) candidates(fills [2]string) []answer {
	checks := d.checks
	switch d.kind {
	case "collection", "text":
		out := make([]answer, 0, 2*maxReplayCandidateLen+1)
		for j, fill := range fills {
			if fill == "" {
				continue
			}
			for n := j; n <= maxReplayCandidateLen; n++ {
				raw := strings.Repeat(fill, n)
				if d.kind == "collection" {
					raw = "[" + strings.TrimSuffix(strings.Repeat(fill+", ", n), ", ") + "]"
				}
				out = append(out, answer{d.kind, raw})
			}
		}
		return out
	case "number":
		out := []answer{number(0), number(1), number(-1)}
		for _, p := range checks {
			if p.want.Kind == "number" {
				out = append(out, boundaries(p.want.int())...)
			}
		}
		return out
	case "float":
		// Halves are exact in binary64 and never integers.
		out := []answer{{"float", "0.5"}, {"float", "-0.5"}}
		for _, p := range checks {
			if n := p.want.int(); p.want.Kind == "number" && n < 1<<51 && n > -(1<<51) {
				out = append(out, answer{"float", strconv.FormatFloat(float64(n)+0.5, 'f', -1, 64)}, answer{"float", strconv.FormatFloat(float64(n)-0.5, 'f', -1, 64)})
			}
		}
		return out
	case "bool":
		return []answer{{Kind: "bool", Raw: "false"}, {Kind: "bool", Raw: "true"}}
	case "object":
		obj := map[string]any{}
		other := map[string]any{}
		for _, p := range checks {
			if p.op != "field_type" || p.field == "" {
				continue
			}
			switch p.want.Kind {
			case "text":
				obj[p.field], other[p.field] = "", "a"
			case "number":
				obj[p.field], other[p.field] = 0, 1
			case "float":
				obj[p.field], other[p.field] = 0.5, 1.5
			case "bool":
				obj[p.field], other[p.field] = false, true
			case "collection":
				obj[p.field], other[p.field] = []any{}, []any{}
			case "object":
				obj[p.field], other[p.field] = map[string]any{}, map[string]any{}
			default:
				return nil
			}
		}
		first, _ := json.Marshal(obj)
		second, _ := json.Marshal(other)
		return []answer{{"object", string(first)}, {"object", string(second)}}
	}
	return nil
}
