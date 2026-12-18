# Query vocabulary

Schema `thinmint.rules/v1` using `thinmint.ops/v1`.

## Scopes

- `assertion`  actual Value, assertion Check, expected Value, test Test
- `change`  after Test, before Test, change Change
- `family`  families []Family, family Family
- `table`  tables []Family
- `test`  test Test

## Types

- `Case`  checks []Check, operations []Operation, parameters []Value
- `CasePair`  left Case, right Case
- `Change`  added []Check, after Test, before Test, losses []Loss, pairs []CasePair, removed []Check, values []Value
- `Check`  actual_slice Slice, controls []Value, expected Value, expected_slice Slice, message Value, operands []Value, slice Slice, subject Value
- `CheckPair`  left Check, right Check
- `ConstraintObservation`  check Check, expected Value, operation Operation, result Value
- `Effect`  subject Value
- `Family`  cases []Case, pairs []CasePair
- `Loop`  checks []Check, element Value
- `LoopVisit`  iterations Count, loop Loop
- `Loss`  after []ConstraintObservation, before ConstraintObservation
- `Observation`  checks []Check, others []Check, result Value
- `Operation`  arguments []Value, configuration Operation, effects []Effect, observations []ConstraintObservation, results []Value, returned Value, summary Summary
- `Output`  identity Value, inputs []Value, result Value
- `Path`  assumptions []Operation, checks []Check, compared Value, constant Value, guard Value, operations []Operation, visits []LoopVisit
- `Slice`  leaves []Value, operations []Operation, values []Value
- `Summary`  checks []Check, effects []Effect, guards []Value, outputs []Output
- `Test`  arguments []Value, checks []Check, constraints []ConstraintObservation, loops []Loop, observations []Observation, operations []Operation, pairs []CheckPair, parameters []Value, paths []Path, results []Value, subjects []Value, values []Value
- `Value`  arguments []Value, dependencies []Value, origin Operation

## Operand choices

- `ComparisonSubstitute(both_missing)`
- `EffectSubstitute(omit_write)`
- `FamilySubstitute(argument, constant, empty, success)`
- `ObservationKind(execution, presence, type, cardinality, membership, projection, equality, relationship, effect)`
- `ObservationSubstitute(membership, zero_size, identity, duplicate, reversed, constant, argument, empty, success)`
- `PairSubstitute(constant, swapped)`
- `ScalarSubstitute(argument, constant, empty, success)`

## Native facts

- `accepts(Test, Value, ScalarSubstitute)`
- `accepts_after(Change, Value)`
- `accepts_before(Change, Value)`
- `accepts_comparison(Test, Check, ComparisonSubstitute)`
- `accepts_effect(Test, Operation, EffectSubstitute)`
- `accepts_family(Family, FamilySubstitute)`
- `accepts_iteration(Test, Loop)`
- `accepts_literal(Check, Value)`
- `accepts_observation(Observation, ObservationSubstitute)`
- `accepts_pair(CasePair, PairSubstitute)`
- `accepts_sequence(Test, Value)`
- `alternatives(Test, Value)`
- `ambient(Value)`
- `ambiguous_failure(Check)`
- `boolean(Value)`
- `boundary(Check)`
- `broad_failure(Check)`
- `call_free(Slice)`
- `caught_failure(Path)`
- `check_kind(Check, ObservationKind)`
- `closed_checks(Test)`
- `collection(Value)`
- `complementary(Check, Value)`
- `complete(Test)`
- `conditional(Path)`
- `configured_value(Operation, Value)`
- `consistent(Test, Value, Value)`
- `contains([]T, T)`
- `depends_on(Value, Value)`
- `direct_observation(ConstraintObservation)`
- `direct_operands(Check)`
- `distinct_inputs(Case, Case)`
- `double_derived(Value)`
- `early_return(Path)`
- `empty_input(Check)`
- `empty_value(Value)`
- `equality(Check)`
- `equality_branch(Path)`
- `equivalent_domain(Case, Case)`
- `error_result(Value)`
- `escapes(Effect)`
- `establishes(ConstraintObservation, ObservationKind)`
- `excludes(Check)`
- `file_constant(Test, Value)`
- `handler_path(Path)`
- `identity_projection(Value, Value)`
- `immutable(Value)`
- `implies(Check, Check)`
- `independent_expectation(ConstraintObservation)`
- `independently_constrains(Check, Operation)`
- `inert(Check)`
- `interaction(Check)`
- `isolated_result(Observation)`
- `item_iteration(Loop)`
- `iterated_membership(Operation, Loop)`
- `joint_path(Test)`
- `killed(Value)`
- `lenient_mark(Test)`
- `literal(Value)`
- `lost_oracle(Check, Check)`
- `member(Value)`
- `member_call(Value)`
- `membership(Check)`
- `message_of(Value, Value)`
- `mock_setup(Operation)`
- `nonexact(Case)`
- `normalized_equality(Test, Check)`
- `null_literal(Value)`
- `nullable_lookup(Value)`
- `number(Value)`
- `observable(Effect)`
- `observations_complete(Operation)`
- `observes_effect(Check, Operation)`
- `ordering(Check)`
- `overwrites(Operation, Value)`
- `paired(Check, Check)`
- `pattern(Check)`
- `pattern_message(Check)`
- `positive_constant(Check)`
- `presence(Check)`
- `production(Operation)`
- `projects_from(Value, Value)`
- `pure(Operation)`
- `reachable(Check)`
- `reached(Test, Value)`
- `replaces(Operation, Operation)`
- `resolved_output(Output)`
- `returned_expression(Operation, Value)`
- `same(T, T)`
- `same_expression(Case, Case)`
- `same_inputs(Operation, Operation)`
- `same_operation(Case, Case)`
- `same_origin(Value, Value)`
- `same_setup(Case, Case)`
- `same_shape(Case, Case)`
- `same_slice(Case, Case)`
- `same_spelling(Check)`
- `same_state(Operation, Operation)`
- `same_target(Operation, Operation)`
- `same_value(Value, Value)`
- `same_view(Value, Value)`
- `scalar_projection(Operation, Value)`
- `size(Value)`
- `skipped(Test)`
- `strict_subset(Case, Case)`
- `successful(Path)`
- `summarized(Summary)`
- `text(Value)`
- `total(Operation)`
- `tracked_expectation(Check)`
- `tracked_read(Value)`
- `transforms(Operation)`
- `true_literal(Value)`
- `truncating_loop(Loop)`
- `truthiness(Check)`
- `universal(Check)`
- `unsettled(Check)`
- `used(Value)`
- `varying_input(Case, Case)`
- `verifies_invocation(Check, Operation)`
- `wide_tolerance(Test, Check)`
- `wildcard(Value)`

## Witnesses and allowed subjects

- `case_matrix(Case, CasePair, Family)`
- `effect_trace(Operation, Effect)`
- `feasible_path(Path)`
- `implication(CheckPair)`
- `observation_trace(ConstraintObservation)`
- `paired_slice(Value, Operation, Check, CheckPair)`
- `revision_pair(Loss, CasePair, Change, Check, Value)`
- `source_span(Check, Value, Operation, CheckPair)`
- `typed_value(Loop, Value, Check, Observation)`
