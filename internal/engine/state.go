package engine

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

type recordState map[string]answer

type fieldRequirement struct {
	key string
	constraint
}

// A store summary supplies a concrete post-state. For a returned record,
// only the result binding is substituted and the input shape is assumed.
func stateReplacement(t *graph.Test, v *graph.Value, mode string) (answer, bool) {
	if v.ShapeKind != graph.RecordLiteral || t.HasWrites || t.Skipped || len(t.Operations) != 1 || len(t.Checks) > 64 || !jointPath(t) {
		return answer{}, false
	}
	op := t.Operations[0]
	if len(op.Arguments) == 0 || op.Arguments[0] != v || len(op.Results) != 1 || op.Results[0].Unknown {
		return answer{}, false
	}
	for _, arg := range op.Arguments[1:] {
		if _, ok := scalarInput(arg); !ok {
			return answer{}, false
		}
	}
	fields, ok := graph.RecordFields(v)
	if !ok {
		return answer{}, false
	}
	before := recordState{}
	for name, field := range fields {
		value, ok := scalarInput(field)
		if !ok {
			return answer{}, false
		}
		before[name] = value
	}
	post := maps.Clone(before)
	receiver := op.Results[0]
	if len(op.Effects) > 0 {
		if len(op.Effects) != 1 || op.Unknown || op.Summary == nil || !op.Summary.Complete {
			return answer{}, false
		}
		write := op.Effects[0]
		saved, ok := scalarInput(write.Stored)
		if !ok || write.Escapes || write.Kind != "write" || write.Subject != v || saved.Kind != before[write.Field].Kind || saved == before[write.Field] {
			return answer{}, false
		}
		post[write.Field] = saved
		receiver = v
	} else if receiver.Type != "" && receiver.Type != "collection" {
		return answer{}, false
	}
	var checks []fieldRequirement
	observed := map[string]bool{}
	for _, c := range t.Checks {
		subject, p, ok := lower(c)
		if !ok || c.Path != op.Path || subject == nil {
			return answer{}, false
		}
		if p.want.Kind == "number" {
			if len(c.Operands) != 2 {
				return answer{}, false
			}
			operand := c.Operands[1]
			if operand == subject {
				operand = c.Operands[0]
			}
			if _, exact := scalarInput(operand); !exact {
				return answer{}, false
			}
		}
		if receiver == v && subject == op.Results[0] {
			result, ok := scalarInput(op.Returned)
			if !ok || p.eval(result) != query.True {
				return answer{}, false
			}
			continue
		}
		key, ok := graph.RecordField(subject, receiver)
		if !ok || subject.Path != op.Path || receiver == v && subject.Start < op.End || before[key].Kind == "" {
			return answer{}, false
		}
		if receiver != v && p.op == "equal" {
			if p.want.Kind != before[key].Kind {
				return answer{}, false
			}
			post[key] = p.want
		}
		observed[key] = true
		checks = append(checks, fieldRequirement{key, p})
	}
	if len(checks) == 0 || !post.satisfies(checks) {
		return answer{}, false
	}
	switch mode {
	case "unchanged":
		if !before.satisfies(checks) {
			return answer{}, false
		}
		return before.witness("unchanged record")
	case "discard_previous":
		// Require an observed update to distinguish lost preservation from a
		// no-op. Keep the checked fields and reset only unobserved fields.
		if before.satisfies(checks) {
			return answer{}, false
		}
		changed := false
		for name, prior := range before {
			if observed[name] || prior.empty() {
				continue
			}
			switch prior.Kind {
			case "number":
				post[name] = number(0)
			case "text":
				post[name] = answer{"text", ""}
			case "bool":
				post[name] = answer{"bool", "false"}
			default:
				return answer{}, false
			}
			changed = true
		}
		if !changed || !post.satisfies(checks) {
			return answer{}, false
		}
		return post.witness("reset record")
	}
	return answer{}, false
}

func (s recordState) satisfies(checks []fieldRequirement) bool {
	return !slices.ContainsFunc(checks, func(c fieldRequirement) bool { return c.eval(s[c.key]) != query.True })
}

func (s recordState) witness(kind string) (answer, bool) {
	fields := map[string]any{}
	for name, v := range s {
		switch v.Kind {
		case "bool":
			fields[name] = v.Raw == "true"
		case "number":
			fields[name] = v.int()
		case "text":
			fields[name] = v.Raw
		default:
			return answer{}, false
		}
	}
	raw, err := json.Marshal(fields)
	return answer{kind, string(raw)}, err == nil && len(raw) <= 4096
}
