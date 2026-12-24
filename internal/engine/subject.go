package engine

import (
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A field name alone cannot tell apart the results of fetch(1) and fetch(2)
// after the same variable has held both. Never compare a truncated key.
func revisionCheckKey(c *graph.Check) string {
	key, _ := operandKey(c.Operands, nil, c.Kind, c.Variant)
	return key
}

const inputLimit = 4096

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
		} else if v.Name == "" && !v.IndexAccess || len(v.Args) == 0 && v.Receiver == nil {
			raw = v.Raw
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
