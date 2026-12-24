package engine

import (
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A field name alone cannot tell apart the results of fetch(1) and fetch(2)
// after the same variable has held both. Never compare a truncated key.
func revisionCheckKey(c *graph.Check) string {
	return operandKey(c.Operands, c.Kind, c.Variant)
}

func operandKey(values []*graph.Value, parts ...string) string {
	remaining := 4096
	var add func(*graph.Value) bool
	add = func(v *graph.Value) bool {
		remaining--
		if remaining < 0 || v == nil {
			return false
		}
		raw := ""
		if v.Name == "" && !v.IndexAccess || len(v.Args) == 0 && v.Receiver == nil {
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
			return ""
		}
	}
	return digest(parts...)
}

func subjectInputs(data any) []*graph.Value {
	switch v := data.(type) {
	case *graph.Operation:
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
