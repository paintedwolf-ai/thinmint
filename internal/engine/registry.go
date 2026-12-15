// Package engine supplies test semantics to the general query evaluator.
package engine

import (
	"strings"

	"github.com/paintedwolf-ai/thin/internal/query"
)

type node = query.Node
type fields = map[string]any

func Registry() query.Registry {
	r := query.Registry{
		Fields: map[string]map[string]string{
			"Test":      {"checks": "[]Check", "paths": "[]Path", "loops": "[]Loop", "operations": "[]Operation", "values": "[]Value", "parameters": "[]Value", "pairs": "[]CheckPair"},
			"Check":     {"subject": "Value", "expected": "Value", "operands": "[]Value"},
			"CheckPair": {"left": "Check", "right": "Check"},
			"Path":      {"checks": "[]Check", "visits": "[]LoopVisit", "operations": "[]Operation"},
			"LoopVisit": {"loop": "Loop", "iterations": "Count"},
			"Loop":      {"element": "Value", "checks": "[]Check"},
			"Value":     {"arguments": "[]Value", "origin": "Operation", "dependencies": "[]Value"},
			"Operation": {"results": "[]Value", "arguments": "[]Value", "effects": "[]Effect"},
			"Effect":    {"subject": "Value"},
			"Family":    {"cases": "[]Case", "pairs": "[]CasePair"},
			"Case":      {"checks": "[]Check", "parameters": "[]Value", "operations": "[]Operation"},
			"CasePair":  {"left": "Case", "right": "Case"},
			"Change":    {"pairs": "[]CasePair", "removed": "[]Check", "added": "[]Check", "values": "[]Value", "before": "Test", "after": "Test"},
		},
		Scopes: map[string]map[string]string{
			"assertion": {"test": "Test", "actual": "Value", "expected": "Value", "assertion": "Check"},
			"test":      {"test": "Test"},
			"family":    {"family": "Family"},
			"change":    {"before": "Test", "after": "Test", "change": "Change"},
		},
		Facts: map[string][]string{},
		Witnesses: map[string][]string{
			"source_span": {"Check", "Value", "Operation", "CheckPair"}, "effect_trace": {"Operation", "Effect"}, "feasible_path": {"Path"}, "typed_value": {"Value", "Check"}, "paired_slice": {"Value", "Operation", "Check", "CheckPair"}, "implication": {"CheckPair"}, "case_matrix": {"Case", "CasePair", "Family"}, "revision_pair": {"CasePair", "Change", "Check", "Value"},
		},
	}
	add := func(names string, types ...string) {
		for _, name := range strings.Fields(names) {
			r.Facts[name] = types
		}
	}
	add("member used", "Value")
	add("identity_projection", "Value", "Value")
	add("direct_operands same_spelling positive_constant", "Check")
	add("same", "T", "T")
	add("contains", "[]T", "T")
	add("depends_on same_origin same_value projects_from", "Value", "Value")
	add("ordering reachable excludes equality presence membership pattern truthiness interaction", "Check")
	add("literal immutable tracked_read killed text empty_value boolean", "Value")
	add("production pure total transforms mock_setup", "Operation")
	add("same_target same_inputs same_state", "Operation", "Operation")
	add("overwrites", "Operation", "Value")
	add("escapes observable", "Effect")
	add("successful early_return conditional caught_failure", "Path")
	add("implies paired lost_oracle", "Check", "Check")
	add("independently_constrains observes_effect verifies_invocation", "Check", "Operation")
	add("scalar_projection", "Operation", "Value")
	add("consistent", "Test", "Value", "Value")
	add("alternatives file_constant", "Test", "Value")
	add("accepts", "Test", "Value", "Substitute")
	add("shared_constant", "Family")
	add("nonexact", "Case")
	add("same_shape same_setup same_slice same_expression same_operation distinct_inputs", "Case", "Case")
	add("accepts_pair", "CasePair", "Substitute")
	add("complete skipped", "Test")
	add("accepts_before accepts_after", "Change", "Value")
	return r
}
