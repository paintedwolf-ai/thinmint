// Package engine supplies test semantics to the general query evaluator.
package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type node = query.Node
type fields = map[string]any

const (
	FactClassPrimitive = "primitive"
	FactClassDerivable = "derivable"
	FactClassReplay    = "replay"
)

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
		},
		Fields: map[string]map[string]string{
			"Observation":           {"result": "Value", "checks": "[]Check", "others": "[]Check"},
			"Test":                  {"constraints": "[]ConstraintObservation", "arguments": "[]Value", "results": "[]Value", "observations": "[]Observation", "subjects": "[]Value", "checks": "[]Check", "paths": "[]Path", "regions": "[]Region", "exits": "[]Exit", "loops": "[]Loop", "operations": "[]Operation", "values": "[]Value", "parameters": "[]Value", "pairs": "[]CheckPair"},
			"Region":                {"parent": "Region", "checks": "[]Check", "operations": "[]Operation", "exits": "[]Exit"},
			"Exit":                  {"region": "Region"},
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
	classes := map[string]string{}
	add := func(class, names string, types ...string) {
		for _, name := range strings.Fields(names) {
			r.Facts[name] = types
			classes[name] = class
		}
	}
	// Generic graph primitives.
	add(FactClassPrimitive, "same", "T", "T")
	add(FactClassPrimitive, "contains", "[]T", "T")

	// Region & Exit primitives.
	add(FactClassPrimitive, "region_kind", "Region", "RegionKind")
	add(FactClassPrimitive, "exit_kind", "Exit", "ExitKind")
	add(FactClassPrimitive, "unconditional_exit", "Exit")
	add(FactClassPrimitive, "precedes_in_region", "Exit", "Check")

	// Test / declaration facts.
	add(FactClassPrimitive, "complete closed_checks skipped has_subtests", "Test")
	add(FactClassDerivable, "joint_path lenient_mark", "Test")
	add(FactClassPrimitive, "reached", "Test", "Value")

	// Check facts.
	add(FactClassPrimitive, "check_kind", "Check", "ObservationKind")
	add(FactClassPrimitive, "direct_operands same_spelling", "Check")
	add(FactClassDerivable, "positive_constant universal empty_input", "Check")
	add(FactClassDerivable, "boundary pattern_message ordering reachable excludes equality presence membership pattern truthiness interaction inert broad_failure competing_failure ambiguous_failure unsettled tracked_expectation", "Check")
	add(FactClassDerivable, "complementary", "Check", "Value")
	add(FactClassDerivable, "implies paired lost_oracle", "Check", "Check")
	add(FactClassDerivable, "independently_constrains observes_effect verifies_invocation", "Check", "Operation")
	add(FactClassDerivable, "wide_tolerance normalized_equality", "Test", "Check")

	// ConstraintObservation & Observation facts.
	add(FactClassPrimitive, "establishes", "ConstraintObservation", "ObservationKind")
	add(FactClassDerivable, "direct_observation independent_expectation", "ConstraintObservation")
	add(FactClassDerivable, "isolated_result", "Observation")

	// Value & Slice facts.
	add(FactClassPrimitive, "true_literal member_call size member used collection null_literal nullable_lookup", "Value")
	add(FactClassPrimitive, "error_result literal immutable tracked_read killed text empty_value boolean number wildcard ambient", "Value")
	add(FactClassDerivable, "double_derived", "Value")
	add(FactClassPrimitive, "depends_on same_origin same_value same_view message_of", "Value", "Value")
	add(FactClassDerivable, "projects_from identity_projection", "Value", "Value")
	add(FactClassDerivable, "call_free", "Slice")

	// Operation, Summary, Output, Effect, Path, Loop facts.
	add(FactClassPrimitive, "observations_complete production pure total transforms mock_setup", "Operation")
	add(FactClassPrimitive, "same_target same_inputs same_state", "Operation", "Operation")
	add(FactClassDerivable, "equivalent replaces", "Operation", "Operation")
	add(FactClassPrimitive, "returned_expression configured_value", "Operation", "Value")
	add(FactClassDerivable, "overwrites scalar_projection", "Operation", "Value")
	add(FactClassDerivable, "iterated_membership", "Operation", "Loop")
	add(FactClassPrimitive, "summarized", "Summary")
	add(FactClassPrimitive, "resolved_output", "Output")
	add(FactClassPrimitive, "escapes", "Effect")
	add(FactClassDerivable, "observable", "Effect")
	add(FactClassPrimitive, "successful equality_branch early_return conditional caught_failure handler_path", "Path")
	add(FactClassPrimitive, "item_iteration truncating_loop", "Loop")

	// Case comparison facts.
	add(FactClassDerivable, "nonexact", "Case")
	add(FactClassDerivable, "strict_subset varying_input equivalent_domain", "Case", "Case")
	add(FactClassDerivable, "same_shape same_setup same_slice same_expression same_operation distinct_inputs", "Case", "Case")

	// Replay facts (static witness replay and alternative-answer simulation).
	add(FactClassReplay, "accepts", "Test", "Value", "ScalarSubstitute")
	add(FactClassReplay, "accepts_observation", "Observation", "ObservationSubstitute")
	add(FactClassReplay, "accepts_iteration", "Test", "Loop")
	add(FactClassReplay, "accepts_sequence", "Test", "Value")
	add(FactClassReplay, "accepts_pair", "CasePair", "PairSubstitute")
	add(FactClassReplay, "accepts_family", "Family", "FamilySubstitute")
	add(FactClassReplay, "accepts_effect", "Test", "Operation", "EffectSubstitute")
	add(FactClassReplay, "accepts_comparison", "Test", "Check", "ComparisonSubstitute")
	add(FactClassReplay, "accepts_literal", "Check", "Value")
	add(FactClassReplay, "accepts_before accepts_after", "Change", "Value")
	add(FactClassReplay, "consistent", "Test", "Value", "Value")
	add(FactClassReplay, "alternatives file_constant", "Test", "Value")

	r.FactDocs = defaultFactDocs(r.Facts, classes)
	return r
}

// ValidateRegistryClasses fails closed if any registered fact lacks an explicit
// valid class ("primitive", "derivable", or "replay") or if FactDocs contains
// an unregistered entry.
func ValidateRegistryClasses(r query.Registry) error {
	var problems []string
	for _, name := range slices.Sorted(mapsKeys(r.Facts)) {
		meta, ok := r.FactDocs[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("fact %q missing FactDocs entry", name))
			continue
		}
		switch meta.Class {
		case FactClassPrimitive, FactClassDerivable, FactClassReplay:
		default:
			problems = append(problems, fmt.Sprintf("fact %q has invalid or empty class %q", name, meta.Class))
		}
	}
	for _, name := range slices.Sorted(mapsKeys(r.FactDocs)) {
		if _, ok := r.Facts[name]; !ok {
			problems = append(problems, fmt.Sprintf("FactDocs entry %q is not registered in Facts", name))
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("registry fact classification invalid: %s", strings.Join(problems, "; "))
	}
	return nil
}

func defaultFactDocs(facts map[string][]string, classes map[string]string) map[string]query.FactMeta {
	docs := make(map[string]query.FactMeta, len(facts))
	set := func(question, desc, unknown string, names ...string) {
		for _, n := range names {
			if _, ok := facts[n]; ok {
				docs[n] = query.FactMeta{
					Class:       classes[n],
					Question:    question,
					Description: desc,
					UnknownWhen: unknown,
				}
			}
		}
	}
	set("What can stop a test early", "Control-flow reachability and early termination.", "branches or calls are incomplete",
<<<<<<< HEAD
		"reachable", "successful", "equality_branch", "early_return", "conditional", "caught_failure", "handler_path", "joint_path", "unsettled", "lenient_mark",
		"region_kind", "exit_kind", "unconditional_exit", "precedes_in_region")
=======
		"reachable", "successful", "equality_branch", "early_return", "conditional", "caught_failure", "handler_path", "joint_path", "unsettled", "lenient_mark", "skipped")
>>>>>>> aab69126f08a9327976faf790c8d55c023d040f2
	set("What a check compares", "Assertion operator, operands, and strength.", "assertion roles are unmodeled",
		"check_kind", "establishes", "equality", "presence", "membership", "pattern", "truthiness", "ordering", "boundary", "excludes",
		"pattern_message", "direct_operands", "same_spelling", "positive_constant", "inert", "universal", "empty_input",
		"broad_failure", "competing_failure", "ambiguous_failure", "tracked_expectation", "complementary", "accepts_literal", "wide_tolerance",
		"normalized_equality", "implies", "paired", "lost_oracle", "independently_constrains", "consistent")
	set("Where a value came from", "Value origins, dataflow dependencies, and projections.", "calls or aliases are unresolved",
		"depends_on", "same_origin", "same_value", "projects_from", "same_view", "message_of", "identity_projection",
		"error_result", "literal", "immutable", "tracked_read", "killed", "text", "empty_value", "boolean", "number", "wildcard", "double_derived", "ambient",
		"member", "used", "collection", "null_literal", "member_call", "size", "true_literal", "call_free", "returned_expression", "configured_value",
		"direct_observation", "independent_expectation", "isolated_result", "resolved_output", "scalar_projection", "nullable_lookup")
	set("What effects or mocks do", "Operations, side effects, summaries, and test doubles.", "callees are opaque or unmodeled",
		"production", "pure", "total", "transforms", "mock_setup", "interaction", "same_target", "same_inputs", "same_state", "equivalent", "replaces",
		"overwrites", "escapes", "observable", "summarized", "item_iteration", "truncating_loop", "iterated_membership",
		"observes_effect", "verifies_invocation")
	set("What is not known", "Completeness and closure over checks, paths, and observations.", "any required construct is unresolved",
		"complete", "closed_checks", "observations_complete", "reached")
	set("What alternative answers pass", "Static replay of candidate replacements against modeled checks.", "unsupported projections or budget exhaustion",
		"accepts", "accepts_observation", "accepts_iteration", "accepts_sequence", "accepts_pair", "accepts_family", "accepts_effect", "accepts_comparison",
		"accepts_before", "accepts_after", "file_constant", "alternatives")
	set("How cases or revisions compare", "Pairwise case domains, families, and revision deltas.", "pairing or domain comparison is inconclusive",
		"strict_subset", "varying_input", "equivalent_domain", "same", "contains", "has_subtests",
		"nonexact", "same_shape", "same_setup", "same_slice", "same_expression", "same_operation", "distinct_inputs")

	// Never default an unlisted fact to primitive: leave Class empty if absent
	// from classes so ValidateRegistryClasses and catalog invariants fail closed.
	for name := range facts {
		if _, ok := docs[name]; !ok {
			docs[name] = query.FactMeta{Class: classes[name]}
		}
	}
	return docs
}
