// Package engine supplies test semantics to the general query evaluator.
package engine

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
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
			"ObservationKind":  {"execution", "presence", "type", "cardinality", "membership", "projection", "equality", "relationship", "effect"},
			"ScalarSubstitute": {"argument", "constant", "empty", "success"},
			"FamilySubstitute": {"argument", "constant", "empty", "success"},
			"EffectSubstitute": {"omit_write"},
			"RegionKind":       {"body", "branch", "loop", "handler", "cleanup", "helper", "expected_failure", "detached", "uninvoked"},
			"ExitKind":         {"return", "throw", "fail", "skip", "break", "continue"},
			"FlowKind":         {"def_use", "arg_param", "receiver_member", "result_consumer"},
			"UnknownExtent":    {"call", "variable", "construct", "declaration"},
			"OperatorKind":     {"equal", "not_equal", "present", "variant", "prefix", "suffix", "gt", "ge", "lt", "le", "truthy", "falsy", "contains", "excludes", "pattern", "interaction", "throws", "constant", "inert"},
			"CheckVariant":     {"always_true", "discarded", "expect_type", "negated", "output_only", "pattern_message", "snapshot"},
			"QuantifierKind":   {"all", "any"},
			"RecordKind":       {"arguments", "count"},
		},
		Fields: map[string]map[string]string{
			"Test":                  {"constraints": "[]ConstraintObservation", "arguments": "[]Value", "results": "[]Value", "subjects": "[]Value", "checks": "[]Check", "paths": "[]Path", "regions": "[]Region", "exits": "[]Exit", "flows": "[]FlowEdge", "unknowns": "[]Unknown", "loops": "[]Loop", "operations": "[]Operation", "patches": "[]Operation", "checked_operations": "[]Operation", "values": "[]Value"},
			"Region":                {"parent": "Region", "checks": "[]Check", "operations": "[]Operation", "exits": "[]Exit"},
			"Exit":                  {"region": "Region"},
			"FlowEdge":              {"from": "Value", "to": "Value"},
			"Unknown":               {"call": "Operation", "reach": "[]Value"},
			"Check":                 {"slice": "Slice", "controls": "[]Value", "subject": "Value", "expected": "Value", "message": "Value", "operands": "[]Value", "regions": "[]Region"},
			"Path":                  {"checks": "[]Check", "guard": "Value", "compared": "Value", "constant": "Value", "visits": "[]LoopVisit", "operations": "[]Operation", "assumptions": "[]Operation", "regions": "[]Region", "exits": "[]Exit"},
			"LoopVisit":             {"loop": "Loop", "iterations": "Count"},
			"Loop":                  {"element": "Value", "checks": "[]Check", "sources": "[]Value"},
			"Value":                 {"arguments": "[]Value", "origin": "Operation", "dependencies": "[]Value", "iterable": "Value", "double": "Value"},
			"Slice":                 {"values": "[]Value", "leaves": "[]Value", "operations": "[]Operation"},
			"Loss":                  {"before": "ConstraintObservation", "after": "[]ConstraintObservation"},
			"ConstraintObservation": {"operation": "Operation", "result": "Value", "expected": "Value", "check": "Check"},
			"Operation":             {"observations": "[]ConstraintObservation", "returned": "Value", "configuration": "Operation", "results": "[]Value", "arguments": "[]Value", "effects": "[]Effect"},
			"Effect":                {"subject": "Value"},
			"Family":                {"cases": "[]Case", "pairs": "[]CasePair"},
			"Case":                  {"checks": "[]Check", "operations": "[]Operation"},
			"CasePair":              {"left": "Case", "right": "Case"},
			"Change":                {"losses": "[]Loss", "pairs": "[]CasePair", "removed": "[]Check", "added": "[]Check", "values": "[]Value", "before": "Test", "after": "Test"},
		},
		Scopes: map[string]map[string]string{
			"test":   {"test": "Test"},
			"table":  {"tables": "[]Family"},
			"family": {"family": "Family", "families": "[]Family"},
			"change": {"before": "Test", "after": "Test", "change": "Change"},
		},
		Facts: map[string][]string{},
		Witnesses: map[string][]string{
			"source_span": {"Check", "Value", "Operation"}, "effect_trace": {"Operation", "Effect"}, "feasible_path": {"Path"}, "typed_value": {"Loop", "Value", "Check"}, "paired_slice": {"Value", "Operation", "Check"}, "case_matrix": {"Case", "CasePair", "Family"}, "observation_trace": {"ConstraintObservation"}, "revision_pair": {"Loss", "CasePair", "Change", "Check", "Value"},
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
	add(FactClassPrimitive, "settled block_region", "Region")
	add(FactClassPrimitive, "region_encloses", "Region", "Check")
	add(FactClassPrimitive, "exit_kind", "Exit", "ExitKind")
	add(FactClassPrimitive, "unconditional_exit exit_caught", "Exit")
	add(FactClassPrimitive, "precedes_in_region exit_check", "Exit", "Check")
	add(FactClassPrimitive, "on_modeled_path all_paths_exit_before", "Test", "Check")
	add(FactClassPrimitive, "checks_nothing_on occurs always_taken", "Test", "Path")
	add(FactClassPrimitive, "modeled_check", "Check")

	// Flow & Unknown primitives (FM04, FM05).
	add(FactClassPrimitive, "flow_kind", "FlowEdge", "FlowKind")
	add(FactClassPrimitive, "records", "Value", "RecordKind")
	add(FactClassPrimitive, "same_recording", "Value", "Value")
	add(FactClassPrimitive, "flows_to input_to", "Value", "Value")
	add(FactClassPrimitive, "unknown_extent", "Unknown", "UnknownExtent")
	add(FactClassPrimitive, "unknown_reaches", "Unknown", "Value")

	// Test / declaration facts.
	add(FactClassPrimitive, "skipped has_subtests explicit_failure calls_resolved", "Test")

	// Check facts.
	add(FactClassPrimitive, "check_kind", "Check", "ObservationKind")
	add(FactClassPrimitive, "check_operator", "Check", "OperatorKind")
	add(FactClassPrimitive, "check_variant", "Check", "CheckVariant")
	add(FactClassPrimitive, "direct_operands same_spelling root_failure binds_caught single_operand binary_operands has_controls", "Check")
	add(FactClassPrimitive, "inspects_caught", "Check", "Check")
	add(FactClassDerivable, "production_value", "Value")
	add(FactClassDerivable, "complementary", "Check", "Value")
	add(FactClassDerivable, "lost_oracle", "Check", "Check")
	add(FactClassDerivable, "independently_constrains observes_effect", "Check", "Operation")
	add(FactClassDerivable, "wide_tolerance", "Test", "Check")

	// ConstraintObservation & Observation facts.
	add(FactClassPrimitive, "establishes", "ConstraintObservation", "ObservationKind")
	add(FactClassPrimitive, "direct_observation weak_part", "ConstraintObservation")
	add(FactClassDerivable, "independent_expectation", "ConstraintObservation")

	// Value & Slice facts.
	add(FactClassPrimitive, "true_literal size collection null_literal", "Value")
	add(FactClassPrimitive, "error_result literal immutable killed text empty_value always_truthy possibly_empty_iterable boolean number wildcard ambient testing_handle", "Value")
	add(FactClassPrimitive, "double_derived", "Value")
	add(FactClassPrimitive, "quantifier_kind", "Value", "QuantifierKind")
	add(FactClassPrimitive, "same_value", "Value", "Value")

	// Operation, Summary, Output, Effect, Path, Loop facts.
	add(FactClassPrimitive, "observations_complete production pure total mock_setup fallible multi_failure_exit", "Operation")
	add(FactClassPrimitive, "compatible_failure", "Operation", "Check")
	add(FactClassPrimitive, "same_target same_inputs same_state replaces", "Operation", "Operation")
	add(FactClassPrimitive, "returned_expression configured_value", "Operation", "Value")
	add(FactClassPrimitive, "iterated_membership", "Operation", "Loop")
	add(FactClassPrimitive, "escapes has_subject", "Effect")
	add(FactClassPrimitive, "equality_branch", "Path")
	add(FactClassPrimitive, "item_iteration truncating_loop", "Loop")

	// Case comparison facts.
	add(FactClassDerivable, "nonexact", "Case")
	add(FactClassDerivable, "same_setup same_operation distinct_inputs", "Case", "Case")

	// Replay facts (static witness replay and alternative-answer simulation).
	add(FactClassReplay, "accepts", "Test", "Value", "ScalarSubstitute")
	add(FactClassReplay, "accepts_iteration", "Test", "Loop")
	add(FactClassReplay, "accepts_sequence", "Test", "Value")
	add(FactClassReplay, "accepts_empty_collection", "Test", "Value")
	add(FactClassReplay, "accepts_family", "Family", "FamilySubstitute")
	add(FactClassReplay, "accepts_effect", "Test", "Operation", "EffectSubstitute")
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
	doc := func(name, question, capID, desc, unknownWhen string) {
		if _, ok := facts[name]; ok {
			docs[name] = query.FactMeta{
				Class:       classes[name],
				Question:    question,
				Description: desc,
				UnknownWhen: unknownWhen,
				Capability:  capID,
			}
		}
	}

	const (
		qEarly   = "What can stop a test early"
		qCheck   = "What a check compares"
		qValue   = "Where a value came from"
		qEffect  = "What effects or mocks do"
		qUnknown = "What is not known"
		qAlt     = "What alternative answers pass"
		qCompare = "How cases or revisions compare"
	)

	// What can stop a test early
	doc("equality_branch", qEarly, "branches_and_loops", "Path guard compares a value for equality against a constant.", "guard expression is unmodeled or non-equality branch is ambiguous")
	doc("skipped", qEarly, "declarations", "Test declaration is unconditionally marked skipped.", "never")
	doc("region_kind", qEarly, "branches_and_loops", "Region has the named structural kind (body, branch, loop, handler, cleanup, expected_failure, detached, uninvoked).", "a branch on what a recovered failure gives may run without one, or nothing says whether a function runs")
	doc("settled", qEarly, "settlement", "Detached region is explicitly awaited, joined, or settled before the test exits.", "channel aliasing, unmodeled synchronization, or audit budget prevents proving whether the region settles")
	doc("block_region", qEarly, "expected_failures", "Region wraps a multi-statement expected-failure block (e.g., with-statement scope).", "never")
	doc("region_encloses", qEarly, "branches_and_loops", "Region directly contains or encloses the check without crossing a handler or cleanup boundary.", "check owner is missing")
	doc("exit_kind", qEarly, "fatality", "Control-flow exit transfers via the named kind (return, throw, fail, skip, break, continue).", "never")
	doc("unconditional_exit", qEarly, "fatality", "Control-flow exit executes unconditionally within its enclosing region.", "never")
	doc("exit_caught", qEarly, "branches_and_loops", "Throw exit is intercepted by a matching exception handler region.", "never")
	doc("exit_check", qEarly, "fatality", "Throw exit originated from the given assertion check.", "never")
	doc("precedes_in_region", qEarly, "fatality", "Control-flow exit precedes the check within its region or an enclosing active region.", "check owner is missing")
	doc("on_modeled_path", qEarly, "fatality", "Check executes on at least one modeled control-flow path before any construct unknown.", "body control flow is incomplete, no paths are modeled, or whether a path gets to the check is not known")
	doc("all_paths_exit_before", qEarly, "fatality", "Every modeled control-flow path terminates via return, fail, skip, or uncaught throw before the check.", "body control flow is incomplete, no paths are modeled, any path is unknown, or a path gets to the check only if an unresolved call throws")
	doc("occurs", qEarly, "branches_and_loops", "Each run on which the test passes takes the control-flow path. Never false.", "another path of the test can pass, or the path is unknown or merged")
	doc("always_taken", qEarly, "branches_and_loops", "Each run of the test takes the control-flow path, because no other path exists. Never false.", "another path of the test exists, or the path is unknown or merged")
	doc("checks_nothing_on", qEarly, "branches_and_loops", "No check runs on the control-flow path.", "the path is unknown or merged, or an unknown call on it gets a value that a check could be about")
	doc("modeled_check", qEarly, "checks", "Check is lowered to a modeled non-inert assertion rather than an unmodeled condition.", "check is an unmodeled condition or inert")

	// What a check compares
	doc("check_kind", qCheck, "checks", "Check establishes the named observation kind (equality, presence, type, cardinality, membership, projection, relationship, effect).", "check is an unmodeled condition")
	doc("check_operator", qCheck, "checks", "Check uses the named fine-grained operator (equal, not_equal, present, variant, prefix, suffix, gt, ge, lt, le, truthy, falsy, contains, excludes, pattern, interaction, throws, constant, inert).", "check is an unmodeled condition (except inert, which is false on real checks), or code that is not known may fail the test for the comparison")
	doc("check_variant", qCheck, "checks", "Check carries the named static variant (always_true, discarded, negated, output_only, pattern_message, snapshot).", "never")
	doc("single_operand", qCheck, "checks", "Check has exactly one modeled operand.", "never")
	doc("binary_operands", qCheck, "checks", "Check has exactly two modeled operands.", "never")
	doc("has_controls", qCheck, "checks", "Check is guarded by one or more control conditions.", "never")
	doc("establishes", qCheck, "checks", "Constraint observation establishes the named observation kind on its target operation.", "never")
	doc("direct_operands", qCheck, "checks", "Check compares its subject and expected operands directly without wrapper projections.", "never")
	doc("same_spelling", qCheck, "checks", "Both operands of a binary check have identical source spelling.", "never")
	doc("root_failure", qCheck, "expected_failures", "Expected-failure check binds a broad root failure type from its framework table without a message or pattern constraint.", "exception type argument binding is unresolved")
	doc("binds_caught", qCheck, "expected_failures", "Expected-failure check binds the caught failure value to a local variable for follow-up inspection.", "never")
	doc("inspects_caught", qCheck, "expected_failures", "First check depends on the caught failure value bound by the second expected-failure check.", "never")
	doc("complementary", qCheck, "checks", "Branch guard is written as the direct negation of the check's equality, on the same operands in the same order. False means only that it is not written that way; the branch may still settle the check.", "check is unmodeled or guard/operand is unresolved")
	doc("accepts_literal", qCheck, "checks", "Check passes when its subject is replaced by the given literal value.", "check or literal operand cannot be lowered or replayed")
	doc("wide_tolerance", qCheck, "tolerances", "Approximate numeric check uses a tolerance wide enough to admit zero or an input argument.", "tolerance or subject value cannot be evaluated")
	doc("lost_oracle", qCheck, "checks", "Revised check drops an equality or independent constraint present in the base check.", "check constraints cannot be lowered")
	doc("independently_constrains", qCheck, "checks", "Check constrains an operation's result independently of the compared expression.", "check or operation dataflow is incomplete")
	doc("consistent", qCheck, "checks", "Two values are simultaneously consistent with all modeled checks in the test.", "constraints on either value cannot be lowered or replayed")

	// Where a value came from
	doc("flow_kind", qValue, "value_flow", "Direct value-flow edge has the named kind (def_use, arg_param: actual argument to call site, receiver_member, result_consumer).", "never")
	doc("flows_to", qValue, "value_flow", "First value flows transitively to the second value within the bounded slice.", "flow passes only through an unresolved call, or the backward slice hits an unknown value or the 4096-node bound")
	doc("input_to", qValue, "value_flow", "First value is read while computing the second, including as an argument of an unresolved call.", "backward slice hits an unknown value or the 4096-node bound")
	doc("same_value", qValue, "value_flow", "Both values denote the same statically known constant or binding.", "never")
	doc("error_result", qValue, "value_flow", "Value represents an error or exception return slot.", "never")
	doc("literal", qValue, "value_flow", "Value is a compile-time literal constant.", "never")
	doc("immutable", qValue, "value_flow", "Value is proven immutable (primitive, literal, or unmutated binding).", "aliasing or mutation cannot be ruled out")
	doc("killed", qValue, "value_flow", "Binding is overwritten or reassigned before the check site.", "never")
	doc("text", qValue, "value_flow", "Value has statically established text/string type.", "the value's type is not established")
	doc("empty_value", qValue, "value_flow", "Literal value is empty (\"\", 0, false, or []).", "never")
	doc("always_truthy", qValue, "value_flow", "Value is statically always truthy (e.g. non-empty literal, function, or un-awaited coroutine).", "value is unknown")
	doc("possibly_empty_iterable", qValue, "branches_and_loops", "Iterable value can be empty at runtime according to static iteration bounds.", "iterable cardinality is unmodeled")
	doc("quantifier_kind", qValue, "universal_quantifiers", "Value is a universal or existential quantifier expression (all or any).", "value is unknown")
	doc("boolean", qValue, "value_flow", "Value has statically established boolean type.", "never")
	doc("number", qValue, "value_flow", "Value has statically established numeric type.", "never")
	doc("wildcard", qValue, "interactions", "Value is a wildcard or any-argument matcher in an interaction assertion.", "a call that is not resolved gives the value")
	doc("double_derived", qValue, "auto_member_doubles", "Value originates from an unconfigured auto-member test double.", "value or its producing operation is unknown")
	doc("ambient", qValue, "ambient_reads", "Value reads an ambient environment variable or platform flag.", "an unresolved call gave the value")
	doc("production_value", qValue, "value_flow", "Value comes from the code under test: a call gave it or a module holds it, also if the test computed with it.", "a call that the value comes from is not resolved, or no source shows what a name stands for")
	doc("testing_handle", qValue, "declarations", "Value is a resolved framework testing handle parameter (such as *testing.T).", "never")
	doc("collection", qValue, "value_flow", "Value is a lowered collection, array, or map literal expression.", "never")
	doc("null_literal", qValue, "value_flow", "Value is a null/nil/None/undefined literal.", "never")
	doc("size", qValue, "size_projections", "Value is the length or size projection of a collection or string.", "size projection receiver or standard binding cannot be established")
	doc("true_literal", qValue, "value_flow", "Value is the boolean literal true.", "never")
	doc("returned_expression", qValue, "value_flow", "Value matches the expression returned by the operation's summarized body.", "operation summary is unavailable")
	doc("configured_value", qValue, "interactions", "Value is the return value configured on a test double setup call.", "operation or configuration is unknown, arity is not 1, or either operand is non-literal")
	doc("direct_observation", qValue, "checks", "Constraint observation inspects the operation's result directly rather than a derived field.", "never")
	doc("weak_part", qValue, "checks", "Constraint observation says only presence, type or size of a part of the operation's result.", "never")
	doc("independent_expectation", qValue, "checks", "Constraint observation compares against an expectation independent of the operation's own result.", "expectation provenance is incomplete")

	// What effects or mocks do
	doc("production", qEffect, "value_flow", "Operation calls production (non-test, non-helper) code.", "target identity is unresolved")
	doc("pure", qEffect, "value_flow", "Operation has no modeled observable side effects.", "callee body or summary is unresolved")
	doc("total", qEffect, "value_flow", "Operation is summarized as returning normally without throwing.", "callee body or summary is unresolved")
	doc("mock_setup", qEffect, "interactions", "Operation configures a test double, stub, or mock.", "never")
	doc("fallible", qEffect, "expected_failures", "Operation is not known total or mock setup, so it may raise or panic.", "never")
	doc("compatible_failure", qEffect, "expected_failures", "Operation can fail in a way compatible with the expected-failure check contract.", "typed failure contract or callee failure exits are unresolved")
	doc("multi_failure_exit", qEffect, "expected_failures", "Resolved callee of the operation contains at least two distinct failure exit sites.", "never")
	doc("same_target", qEffect, "value_flow", "Two operations resolve to the same callee symbol.", "either callee is unresolved")
	doc("same_inputs", qEffect, "value_flow", "Two operations are invoked with statically equivalent arguments.", "arguments are unmodeled or non-comparable")
	doc("same_state", qEffect, "value_flow", "Two operations execute under the same modeled receiver/setup state.", "intervening mutations or unresolved calls obscure state")
	doc("replaces", qEffect, "target_patching", "First operation patches or replaces what the second operation calls, and the test or a helper of it makes that call. A call that production code makes is not one of them.", "target resolution is incomplete")
	doc("escapes", qEffect, "value_flow", "Side effect escapes the local test scope.", "never")
	doc("has_subject", qEffect, "value_flow", "Side effect targets a modeled subject value.", "never")
	doc("item_iteration", qEffect, "branches_and_loops", "Loop iterates over elements of a collection or iterable.", "never")
	doc("truncating_loop", qEffect, "branches_and_loops", "Loop zips a dynamic iterable with another sequence without strict length enforcement.", "never")
	doc("iterated_membership", qEffect, "membership_probes", "Loop checks membership of each iterated element against the operation's result.", "never")
	doc("records", qValue, "interactions", "Value is what a test double recorded of its calls: the arguments that it got, or only whether and how often it was called.", "no table says which of them the member holds")
	doc("same_recording", qValue, "interactions", "First double recording observes the same call of the same double as the second recording.", "either value is not a recording or multiple distinct operations reached the double")
	doc("observes_effect", qEffect, "value_flow", "Check observes state modified by the operation's side effect.", "effect target or check subject is unresolved")

	// What is not known
	doc("observations_complete", qUnknown, "value_flow", "Every downstream use of the operation's result is modeled with no unresolved helper receiving it.", "an unresolved helper receives the operation's result or declaration has construct-wide unknowns")
	doc("unknown_extent", qUnknown, "declarations", "Unknown entity affects the named scope extent (call, variable, construct, declaration).", "never")
	doc("unknown_reaches", qUnknown, "value_flow", "Unknown entity reaches the given value directly or through value flow.", "unknown has construct or declaration extent, or target value flow is incomplete")

	// What alternative answers pass
	doc("accepts", qAlt, "checks", "Modeled checks on the value still pass under the named scalar substitute (argument, constant, empty, success).", "candidate domain is unmodeled, non-literal, budget-bounded, or replay is inconclusive")
	doc("accepts_iteration", qAlt, "branches_and_loops", "Loop body checks still pass when the iterated collection is empty or constant.", "loop checks or iterable domain cannot be replayed")
	doc("accepts_sequence", qAlt, "checks", "Modeled sequence checks still pass under a degenerate or reordered sequence.", "sequence constraints cannot be lowered or replayed")
	doc("accepts_empty_collection", qAlt, "checks", "Modeled checks on a collection result still pass when the collection is empty ([]).", "collection checks cannot be lowered or replayed against []")
	doc("accepts_family", qAlt, "declared_rows", "All cases in a test family still pass under one shared substitute.", "family constraints cannot be lowered or replayed")
	doc("accepts_effect", qAlt, "value_flow", "Modeled checks still pass when the operation's side effect is omitted.", "effect observability or checks are incomplete")
	doc("accepts_before", qAlt, "checks", "Value passes all modeled checks in the base revision of a changed test.", "base revision constraints cannot be lowered or replayed")
	doc("accepts_after", qAlt, "checks", "Value passes all modeled checks in the revised test.", "revised constraints cannot be lowered or replayed")
	doc("file_constant", qAlt, "checks", "A single constant satisfies the value's checks across the test file.", "constraints cannot be lowered or candidate budget is exhausted")
	doc("alternatives", qAlt, "checks", "At least two distinct modeled values satisfy all checks on the value.", "constraints cannot be lowered or candidate budget is exhausted")

	// How cases or revisions compare
	doc("same", qCompare, "declarations", "Two graph nodes have identical canonical identity.", "one is what the other's place held before code that may have changed it")
	doc("contains", qCompare, "declarations", "Collection contains the given graph node.", "collection is incomplete and element is not present")
	doc("has_subtests", qCompare, "declarations", "Test declaration registers nested subtests.", "never")
	doc("calls_resolved", qCompare, "declarations", "Every call the test makes, and every call inside those, is resolved, so none can hide a check.", "any call is unresolved or only partly resolved, or a construct or declaration that can hide a call is opaque")
	doc("explicit_failure", qCompare, "declarations", "A modeled path ends in the test's own explicit failure or uncaught throw statement, including one inside a resolved helper.", "body control flow is incomplete, no paths are modeled, or the test takes a value apart that may have another number of parts")
	doc("nonexact", qCompare, "declared_rows", "Case checks admit more than a single exact expected value.", "case constraints cannot be lowered")
	doc("same_setup", qCompare, "declared_rows", "Two cases share identical setup steps.", "never")
	doc("same_operation", qCompare, "declared_rows", "Two cases invoke the same target operation.", "never")
	doc("distinct_inputs", qCompare, "declared_rows", "Two cases pass distinct literal inputs to their target operation.", "never")

	factSurfs, _ := factEligibility(docs, frameworks.Builtin())
	for name, meta := range docs {
		if surfs, ok := factSurfs[name]; ok {
			meta.Surfaces = surfs
			docs[name] = meta
		}
	}

	// Never default an unlisted fact to primitive: leave Class empty if absent
	// from classes so ValidateRegistryClasses fails closed.
	for name := range facts {
		if _, ok := docs[name]; !ok {
			docs[name] = query.FactMeta{Class: classes[name]}
		}
	}
	return docs
}

type narrowConstructBinding struct {
	key       string
	parentCap string
	construct string
}

var narrowConstructBindings = []narrowConstructBinding{
	{key: "truncating_loop", parentCap: "branches_and_loops", construct: "truncating_loop"},
	{key: "field:parameters", parentCap: "declared_rows", construct: "parameter_uses"},
	{key: "exit_caught", parentCap: "branches_and_loops", construct: "handlers"},
	{key: "region_kind:handler", parentCap: "branches_and_loops", construct: "handlers"},
	{key: "accepts_sequence", parentCap: "checks", construct: "sequence_literals"},
	{key: "establishes:type", parentCap: "checks", construct: "typed_observations"},
	{key: "configured_value", parentCap: "interactions", construct: "configured_doubles"},
	{key: "wildcard", parentCap: "interactions", construct: "wildcard_interactions"},
	{key: "block_region", parentCap: "expected_failures", construct: "block_expected_failure"},
	{key: "collection", parentCap: "value_flow", construct: "collection_literals"},
}

// factEligibility computes supported surfaces and per-surface exclusion reasons
// for every registered fact (plus field:parameters and variant/kind-qualified
// facts) under conventions, intersecting narrow construct conformance with the
// parent capability.
func factEligibility(docs map[string]query.FactMeta, conventions *frameworks.Set) (map[string][]string, map[string]map[string]string) {
	allSurfaces := graph.SurfacesWith(conventions)
	factSurfaces := make(map[string][]string, len(docs)+4)
	factReasons := make(map[string]map[string]string, len(docs)+4)
	bindCap := func(key, capID string) {
		var surfs []string
		reasons := map[string]string{}
		for _, s := range allSurfaces {
			if st, exists := s.Capabilities[capID]; !exists || st.Supported {
				surfs = append(surfs, s.Name)
			} else if st.Reason != "" {
				reasons[s.Name] = st.Reason
			}
		}
		factSurfaces[key] = surfs
		if len(reasons) > 0 {
			factReasons[key] = reasons
		}
	}
	for name, meta := range docs {
		if meta.Capability == "" {
			continue
		}
		bindCap(name, meta.Capability)
	}
	bindCap("check_variant:snapshot", "snapshots")
	bindCap("check_variant:pattern_message", "expected_failures")
	bindCap("check_operator:prefix", "text_boundaries")
	bindCap("check_operator:suffix", "text_boundaries")
	bindCap("check_operator:throws", "expected_failures")
	for _, b := range narrowConstructBindings {
		stBySurf := graph.ConstructSupport(b.construct, conventions)
		var surfs []string
		reasons := map[string]string{}
		for _, s := range allSurfaces {
			if pst, ok := s.Capabilities[b.parentCap]; ok && !pst.Supported {
				if pst.Reason != "" {
					reasons[s.Name] = pst.Reason
				}
				continue
			}
			if st, ok := stBySurf[s.Name]; ok && st.Supported {
				surfs = append(surfs, s.Name)
			} else if st.Reason != "" {
				reasons[s.Name] = st.Reason
			}
		}
		factSurfaces[b.key] = surfs
		if len(reasons) > 0 {
			factReasons[b.key] = reasons
		}
	}
	// exit_check requires exception handlers plus a throwing assertion contract
	// from the supplied framework tables (or Python's built-in assert statement).
	handlerSurfs := graph.ConstructSupport("handlers", conventions)
	var throwSurfs []string
	throwReasons := map[string]string{}
	hasCheckMode := func(surface, mode string) bool {
		return conventions.HasEntry(surface, func(e frameworks.Entry) bool {
			return e.Effect == frameworks.Check && e.FailureMode == mode
		})
	}
	for _, s := range allSurfaces {
		if hst, ok := handlerSurfs[s.Name]; !ok || !hst.Supported {
			if hst.Reason != "" {
				throwReasons[s.Name] = hst.Reason
			}
			continue
		}
		if s.Name != "py" && !hasCheckMode(s.Name, frameworks.FailureThrow) {
			if hasCheckMode(s.Name, frameworks.FailureRecordThrow) {
				throwReasons[s.Name] = s.Name + " assertions record the failure before throwing, so a handler cannot rescue the test"
				continue
			}
			throwReasons[s.Name] = "no registered " + s.Name + " test framework declares throwing assertions (failure_mode: throw)"
			continue
		}
		throwSurfs = append(throwSurfs, s.Name)
	}
	factSurfaces["exit_check"] = throwSurfs
	if len(throwReasons) > 0 {
		factReasons["exit_check"] = throwReasons
	}
	return factSurfaces, factReasons
}
