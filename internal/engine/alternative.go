package engine

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A single alternative can differ from a known return. Otherwise two different accepted
// answers show that the checks leave a choice, without naming either as wrong.
type admitted struct {
	first, second answer
}

func (d domain) returned() *graph.Value {
	v := d.subject
	if v.Origin != nil {
		if len(v.Origin.Results) != 1 || v.Origin.Results[0] != v {
			return nil
		}
		v = v.Origin.Returned
	}
	if v == nil || v.Unknown || v.Mutated || v.Killed || len(v.Args) > maxReplayCandidateLen {
		return nil
	}
	return v
}

// Use only scalar kinds seen throughout a literal sequence. Otherwise
// the generated elements stand for positions, never for concrete items.
func sequenceFills(v *graph.Value) ([2]string, bool) {
	texts := [2]string{`""`, `"a"`}
	if v == nil || v.Kind != "collection" || len(v.Args) == 0 {
		return texts, false
	}
	var kind string
	for _, arg := range v.Args {
		x, ok := literal(arg)
		if !ok || kind != "" && kind != x.Kind {
			return texts, false
		}
		kind = x.Kind
	}
	switch kind {
	case "number":
		return [2]string{"0", "1"}, true
	case "bool":
		return [2]string{"false", "true"}, true
	}
	return texts, kind == "text"
}

func (d domain) admitDistinct() (admitted, bool) {
	returned := d.returned()
	original, known := literalValue(returned)
	fills := [2]string{"a", "b"}
	if d.kind == "collection" {
		var modeled bool
		fills, modeled = sequenceFills(returned)
		known = known && modeled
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
		if first.Kind == "" {
			first = cand
			continue
		}
		if !answersEqual(cand, first) {
			return admitted{first, cand}, true
		}
	}
	return admitted{}, false
}

func (p admitted) lengths() (int, int) {
	a, _ := decodeCollectionElements(p.first.Raw)
	b, _ := decodeCollectionElements(p.second.Raw)
	return len(a), len(b)
}

func (p admitted) pair() string {
	if p.first.Kind == "collection" {
		a, b := p.lengths()
		return fmt.Sprintf("admitted lengths %d and %d", a, b)
	}
	display := func(x answer) string {
		if x.Kind == "text" {
			return strconv.Quote(x.Raw)
		}
		return x.Raw
	}
	return "admitted values " + display(p.first) + " and " + display(p.second)
}

func (d domain) candidates(fills [2]string) []answer {
	checks := d.checks
	switch d.kind {
	case "collection", "text":
		out := make([]answer, 0, 2*maxReplayCandidateLen+1)
		for j, fill := range fills {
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
