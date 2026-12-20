// Package engine supplies test semantics to the general query evaluator.
package engine

import (
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type node = query.Node
type fields = map[string]any

func Registry() query.Registry {
	r := query.Registry{
		Choices: map[string][]string{
			"ObservationKind":       {"execution", "presence", "type", "cardinality", "membership", "projection", "equality", "relationship", "effect"},
			"ObservationSubstitute": {"membership", "zero_size", "identity", "duplicate", "reversed", "constant", "argument", "empty", "success"},
			"ScalarSubstitute":      {"argument", "constant", "empty", "success"},
			"FamilySubstitute":      {"argument", "constant", "empty", "success"},
			"PairSubstitute":        {"constant", "swapped"},
			"EffectSubstitute":      {"omit_write"},
			"ComparisonSubstitute":  {"both_missing"},
			"RegionKind":            {"body", "branch", "loop", "handler", "cleanup", "helper", "uninvoked"},
			"ExitKind":              {"return", "throw", "fail", "skip", "break", "continue"},
			"FlowKind":              {"def_use", "arg_param", "receiver_member", "result_consumer"},
			"UnknownExtent":         {"call", "variable", "construct", "declaration"},
			"CandidateKind":         {"empty", "zero", "false", "null", "different_constant", "argument_echo"},
		},
		Fields: map[string]map[string]string{
			"Observation":           {"result": "Value", "checks": "[]Check", "others": "[]Check"},
			"Test":                  {"constraints": "[]ConstraintObservation", "arguments": "[]Value", "results": "[]Value", "observations": "[]Observation", "subjects": "[]Value", "checks": "[]Check", "paths": "[]Path", "regions": "[]Region", "exits": "[]Exit", "flows": "[]FlowEdge", "unknowns": "[]Unknown", "loops": "[]Loop", "operations": "[]Operation", "values": "[]Value", "parameters": "[]Value", "pairs": "[]CheckPair"},
			"Region":                {"parent": "Region", "checks": "[]Check", "operations": "[]Operation", "exits": "[]Exit"},
			"Exit":                  {"region": "Region"},
			"FlowEdge":              {"from": "Value", "to": "Value"},
			"Unknown":               {"call": "Operation", "reach": "[]Value"},
			"Check":                 {"slice": "Slice", "actual_slice": "Slice", "expected_slice": "Slice", "controls": "[]Value", "subject": "Value", "expected": "Value", "message": "Value", "operands": "[]Value"},
			"CheckPair":             {"left": "Check", "right": "Check"},
			"Path":                  {"checks": "[]Check", "guard": "Value", "compared": "Value", "constant": "Value", "visits": "[]LoopVisit", "operations": "[]Operation", "assumptions": "[]Operation"},
			"LoopVisit":             {"loop": "Loop", "iterations": "Count"},
			"Loop":                  {"element": "Value", "checks": "[]Check"},
			"Value":                 {"arguments": "[]Value", "origin": "Operation", "dependencies": "[]Value"},
			"Slice":                 {"values": "[]Value", "leaves": "[]Value", "operations": "[]Operation"},
			"Summary":               {"outputs": "[]Output", "guards": "[]Value", "checks": "[]Check", "effects": "[]Effect"},
			"Output":                {"inputs": "[]Value", "identity": "Value", "result": "Value"},
			"Loss":                  {"before": "ConstraintObservation", "after": "[]ConstraintObservation"},
			"ConstraintObservation": {"operation": "Operation", "result": "Value", "expected": "Value", "check": "Check"},
			"Operation":             {"observations": "[]ConstraintObservation", "summary": "Summary", "returned": "Value", "configuration": "Operation", "results": "[]Value", "arguments": "[]Value", "effects": "[]Effect"},
			"Effect":                {"subject": "Value"},
			"Family":                {"cases": "[]Case", "pairs": "[]CasePair"},
			"Case":                  {"checks": "[]Check", "parameters": "[]Value", "operations": "[]Operation"},
			"CasePair":              {"left": "Case", "right": "Case"},
			"Change":                {"losses": "[]Loss", "pairs": "[]CasePair", "removed": "[]Check", "added": "[]Check", "values": "[]Value", "before": "Test", "after": "Test"},
		},
		Scopes: map[string]map[string]string{
			"assertion": {"test": "Test", "actual": "Value", "expected": "Value", "assertion": "Check"},
			"test":      {"test": "Test"},
			"table":     {"tables": "[]Family"},
			"family":    {"family": "Family", "families": "[]Family"},
			"change":    {"before": "Test", "after": "Test", "change": "Change"},
		},
		Facts: map[string][]string{},
		Witnesses: map[string][]string{
			"source_span": {"Check", "Value", "Operation", "CheckPair"}, "effect_trace": {"Operation", "Effect"}, "feasible_path": {"Path"}, "typed_value": {"Loop", "Value", "Check", "Observation"}, "paired_slice": {"Value", "Operation", "Check", "CheckPair"}, "implication": {"CheckPair"}, "case_matrix": {"Case", "CasePair", "Family"}, "observation_trace": {"ConstraintObservation"}, "revision_pair": {"Loss", "CasePair", "Change", "Check", "Value"},
		},
	}
	add := func(names string, types ...string) {
		for _, name := range strings.Fields(names) {
			r.Facts[name] = types
		}
	}
	add("accepts_iteration", "Test", "Loop")
	add("accepts_sequence", "Test", "Value")
	add("check_kind", "Check", "ObservationKind")
	add("establishes", "ConstraintObservation", "ObservationKind")
	add("direct_observation independent_expectation", "ConstraintObservation")
	add("observations_complete", "Operation")
	add("item_iteration truncating_loop", "Loop")
	add("iterated_membership", "Operation", "Loop")
	add("true_literal", "Value")
	add("member_call size", "Value")
	add("isolated_result", "Observation")
	add("accepts_observation", "Observation", "ObservationSubstitute")
	add("admits", "Observation", "CandidateKind")
	add("accepts_literal complementary", "Check", "Value")
	add("call_free", "Slice")
	add("returned_expression configured_value", "Operation", "Value")
	add("universal empty_input", "Check")
	add("summarized", "Summary")
	add("resolved_output", "Output")
	add("strict_subset varying_input", "Case", "Case")
	add("equivalent_domain", "Case", "Case")
	add("same_view message_of", "Value", "Value")
	add("member used collection null_literal", "Value")
	add("identity_projection", "Value", "Value")
	add("direct_operands same_spelling positive_constant", "Check")
	add("same", "T", "T")
	add("contains", "[]T", "T")
	add("region_kind", "Region", "RegionKind")
	add("exit_kind", "Exit", "ExitKind")
	add("unconditional_exit", "Exit")
	add("precedes_in_region", "Exit", "Check")
	add("flow_kind", "FlowEdge", "FlowKind")
	add("flows_to", "Value", "Value")
	add("unknown_extent", "Unknown", "UnknownExtent")
	add("unknown_reaches", "Unknown", "Value")
	add("depends_on same_origin same_value projects_from", "Value", "Value")
	add("boundary pattern_message ordering reachable excludes equality presence membership pattern truthiness interaction inert broad_failure competing_failure ambiguous_failure unsettled tracked_expectation", "Check")
	add("error_result literal immutable tracked_read killed text empty_value boolean number wildcard double_derived ambient", "Value")
	add("production pure total transforms mock_setup", "Operation")
	add("same_target same_inputs same_state equivalent replaces", "Operation", "Operation")
	add("overwrites", "Operation", "Value")
	add("escapes observable", "Effect")
	add("successful equality_branch early_return conditional caught_failure handler_path", "Path")
	add("implies paired lost_oracle", "Check", "Check")
	add("independently_constrains observes_effect verifies_invocation", "Check", "Operation")
	add("scalar_projection", "Operation", "Value")
	add("consistent", "Test", "Value", "Value")
	add("alternatives file_constant", "Test", "Value")
	add("accepts", "Test", "Value", "ScalarSubstitute")
	add("accepts_family", "Family", "FamilySubstitute")
	add("accepts_effect", "Test", "Operation", "EffectSubstitute")
	add("accepts_comparison", "Test", "Check", "ComparisonSubstitute")
	add("wide_tolerance normalized_equality", "Test", "Check")
	add("nullable_lookup", "Value")
	add("nonexact", "Case")
	add("same_shape same_setup same_slice same_expression same_operation distinct_inputs", "Case", "Case")
	add("accepts_pair", "CasePair", "PairSubstitute")
	add("complete closed_checks skipped joint_path lenient_mark has_subtests", "Test")
	add("reached", "Test", "Value")
	add("accepts_before accepts_after", "Change", "Value")
	r.FactDocs = defaultFactDocs(r.Facts)
	return r
}

func defaultFactDocs(facts map[string][]string) map[string]query.FactMeta {
	docs := make(map[string]query.FactMeta, len(facts))
	set := func(question, desc, unknown string, names ...string) {
		for _, n := range names {
			if _, ok := facts[n]; ok {
				docs[n] = query.FactMeta{Question: question, Description: desc, UnknownWhen: unknown}
			}
		}
	}
	set("What can stop a test early", "Control-flow reachability and early termination.", "branches or calls are incomplete",
		"reachable", "successful", "equality_branch", "early_return", "conditional", "caught_failure", "handler_path", "joint_path", "unsettled", "lenient_mark",
		"region_kind", "exit_kind", "unconditional_exit", "precedes_in_region")
	set("What a check compares", "Assertion operator, operands, and strength.", "assertion roles are unmodeled",
		"check_kind", "establishes", "equality", "presence", "membership", "pattern", "truthiness", "ordering", "boundary", "excludes",
		"pattern_message", "direct_operands", "same_spelling", "positive_constant", "inert", "universal", "empty_input",
		"broad_failure", "competing_failure", "ambiguous_failure", "tracked_expectation", "complementary", "accepts_literal", "wide_tolerance")
	set("Where a value came from", "Value origins, dataflow dependencies, and projections.", "calls or aliases are unresolved",
		"depends_on", "same_origin", "same_value", "projects_from", "same_view", "message_of", "identity_projection",
		"error_result", "literal", "immutable", "tracked_read", "killed", "text", "empty_value", "boolean", "number", "wildcard", "double_derived", "ambient",
		"member", "used", "collection", "null_literal", "member_call", "size", "true_literal", "call_free", "returned_expression", "configured_value",
		"direct_observation", "independent_expectation", "isolated_result", "resolved_output", "flow_kind", "flows_to")
	set("What effects or mocks do", "Operations, side effects, summaries, and test doubles.", "callees are opaque or unmodeled",
		"production", "pure", "total", "transforms", "mock_setup", "interaction", "same_target", "same_inputs", "same_state", "equivalent", "replaces",
		"overwrites", "escapes", "observable", "summarized", "item_iteration", "truncating_loop", "iterated_membership")
	set("What is not known", "Completeness and closure over checks, paths, and observations.", "any required construct is unresolved",
		"closed_checks", "observations_complete", "reached", "unknown_extent", "unknown_reaches")
	set("What alternative answers pass", "Static replay of candidate replacements against modeled checks.", "unsupported projections or budget exhaustion",
		"accepts", "accepts_observation", "admits", "accepts_iteration", "accepts_sequence", "accepts_pair", "accepts_family", "accepts_effect", "accepts_comparison", "file_constant", "alternatives")
	set("How cases or revisions compare", "Pairwise case domains, families, and revision deltas.", "pairing or domain comparison is inconclusive",
		"strict_subset", "varying_input", "equivalent_domain", "same", "contains", "has_subtests")

	for name, sig := range facts {
		if _, ok := docs[name]; !ok {
			docs[name] = query.FactMeta{
				Question:    "General graph relations",
				Description: "Evaluates " + name + "(" + strings.Join(sig, ", ") + ").",
			}
		}
	}
	derivable := map[string]bool{
		"inert": true, "broad_failure": true, "competing_failure": true, "ambiguous_failure": true,
		"unsettled": true, "lenient_mark": true, "positive_constant": true, "pattern_message": true,
		"tracked_expectation": true, "universal": true, "empty_input": true, "double_derived": true,
		"equivalent": true, "replaces": true, "iterated_membership": true, "reachable": true,
		"wide_tolerance": true, "complementary": true, "strict_subset": true, "varying_input": true,
		"equivalent_domain": true,
	}
	replay := map[string]bool{
		"accepts": true, "accepts_observation": true, "admits": true, "accepts_iteration": true, "accepts_sequence": true,
		"accepts_pair": true, "accepts_family": true, "accepts_effect": true, "accepts_comparison": true,
		"accepts_literal": true, "file_constant": true, "alternatives": true,
	}
	for name, meta := range docs {
		switch {
		case replay[name]:
			meta.Class = "replay"
		case derivable[name]:
			meta.Class = "derivable"
		default:
			meta.Class = "primitive"
		}
		docs[name] = meta
	}
	return docs
}
