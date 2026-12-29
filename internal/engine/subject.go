package engine

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A field name alone cannot tell apart the results of fetch(1) and fetch(2)
// after the same variable has held both. Never compare a truncated key.
func revisionCheckKey(c *graph.Check) string {
	if c.Kind != "condition" && !c.Relation.Open {
		key, _ := operandKey(c.Operands, nil, c.Kind, c.Variant)
		return key
	}
	r := c.Relation
	parts := make([]string, 0, 9+len(r.Compares))
	parts = append(parts,
		c.Kind,
		c.Variant,
		strconv.FormatBool(r.Present),
		r.Kind,
		strconv.FormatBool(r.Negated),
		strconv.FormatBool(r.Opposite),
		strconv.FormatBool(r.Open),
		r.View,
		strconv.Itoa(len(r.Compares)),
	)
	parts = append(parts, r.Compares...)
	if r.Open {
		parts = append(parts, string(c.ExpressionHash[:]))
	}
	key, _ := operandKey(c.Operands, nil, parts...)
	return key
}

const inputLimit = 4096

// A slot is a binding to a later result. Only a matching result
// declaration establishes its position independently of the assignment.
func resultCall(v *graph.Value) (call *graph.Value, index int, fixed bool) {
	if v.Kind != "slot" {
		return v, 0, true
	}
	op := v.Origin
	if op == nil || len(op.Results) > inputLimit {
		return nil, -1, false
	}
	i := slices.Index(op.Results, v)
	if i < 1 {
		return nil, -1, false
	}
	return op.Results[0], i, len(op.Results) == len(op.ResultTypes)
}

// A function has a stable syntactic name, but matching syntax cannot
// establish that the inputs to a replay agree on captured values.
func operandKey(values []*graph.Value, written map[*graph.Value]*graph.Operation, parts ...string) (string, bool) {
	comparable := true
	remaining := inputLimit
	var add func(*graph.Value) bool
	add = func(v *graph.Value) bool {
		remaining--
		if remaining < 0 || v == nil {
			return false
		}
		// A single call's own possible effect does not precede its inputs.
		by, changed := written[v]
		if changed && (by == nil || len(values) != 1 || by != values[0].Origin) {
			comparable = false
		}
		if v.Mutated || v.MemberCall && (v.Receiver == nil || v.Receiver.Unknown || v.Receiver.Killed) {
			comparable = false
		}
		if v.Kind == "slot" {
			call, index, fixed := resultCall(v)
			if call == nil {
				return false
			}
			remaining -= len(v.Origin.Results)
			binding := ""
			if !fixed {
				comparable = false
				binding = v.Raw
			}
			parts = append(parts, "slot", strconv.Itoa(index), binding)
			return add(call)
		}
		if op := v.Origin; op != nil && op.Roles != nil {
			remaining -= len(op.Roles.Labels)
			if remaining < 0 {
				return false
			}
			comparable = comparable && !op.Roles.Uncertain
			parts = append(parts, "roles", strconv.Itoa(len(op.Roles.Labels)))
			parts = append(parts, op.Roles.Labels...)
		}
		raw := ""
		if v.Kind == "function" {
			if v.Name == "" {
				return false
			}
			comparable = false
		} else if v.Name == "" && !v.IndexAccess || len(v.Args) == 0 && v.Receiver == nil && !v.BareForm {
			raw = v.Raw
		}
		if v.Kind == "number" {
			if v.NumberKind == graph.UnknownNumber {
				return false
			}
			parts = append(parts, strconv.Itoa(int(v.NumberKind)))
		}
		parts = append(parts, v.Kind, v.Name, raw, strconv.Itoa(len(v.Args)), strconv.FormatBool(v.Receiver != nil))
		if v.Receiver != nil && !add(v.Receiver) {
			return false
		}
		for _, arg := range v.Args {
			if !add(arg) {
				return false
			}
		}
		return true
	}
	for _, operand := range values {
		if !add(operand) {
			return "", false
		}
	}
	return digest(parts...), comparable
}

func subjectInputs(data any) []*graph.Value {
	switch v := data.(type) {
	case *graph.Value:
		return []*graph.Value{v}
	case *graph.Operation:
		// The call carries the argument roles alongside the receiver and values.
		if v.Roles != nil && len(v.Results) != 0 {
			return v.Results[:1]
		}
		for _, result := range v.Results {
			if result != nil && result.Receiver != nil {
				return append([]*graph.Value{result.Receiver}, v.Arguments...)
			}
		}
		return v.Arguments
	case *constraintObservation:
		if v.operation != nil {
			return subjectInputs(v.operation)
		}
	case *graph.Loop:
		if v.Guard != nil {
			return []*graph.Value{v.Guard}
		}
	case *graph.Path:
		var inputs []*graph.Value
		for _, visit := range v.Visits {
			if visit.Loop.Guard != nil {
				inputs = append(inputs, visit.Loop.Guard)
			}
		}
		return inputs
	case *graph.Check:
		return v.Operands
	}
	return nil
}
