# Query vocabulary

Schema `thin.rules/v1` using `thin.ops/v1`.

## Scopes

- `assertion`  actual Value, assertion Check, expected Value, test Test
- `change`  after Test, before Test, change Change
- `family`  family Family
- `test`  test Test

## Types

- `Case`  checks []Check, operations []Operation, parameters []Value
- `CasePair`  left Case, right Case
- `Change`  added []Check, after Test, before Test, pairs []CasePair, removed []Check, values []Value
- `Check`  expected Value, operands []Value, subject Value
- `CheckPair`  left Check, right Check
- `Effect`  subject Value
- `Family`  cases []Case, pairs []CasePair
- `Loop`  checks []Check, element Value
- `LoopVisit`  iterations Count, loop Loop
- `Operation`  arguments []Value, effects []Effect, results []Value
- `Path`  checks []Check, operations []Operation, visits []LoopVisit
- `Test`  checks []Check, loops []Loop, operations []Operation, pairs []CheckPair, parameters []Value, paths []Path, values []Value
- `Value`  arguments []Value, dependencies []Value, origin Operation

## Native facts

- `accepts(Test, Value, Substitute)`
- `accepts_after(Change, Value)`
- `accepts_before(Change, Value)`
- `accepts_pair(CasePair, Substitute)`
- `alternatives(Test, Value)`
- `boolean(Value)`
- `caught_failure(Path)`
- `complete(Test)`
- `conditional(Path)`
- `consistent(Test, Value, Value)`
- `contains([]T, T)`
- `depends_on(Value, Value)`
- `direct_operands(Check)`
- `distinct_inputs(Case, Case)`
- `early_return(Path)`
- `empty_value(Value)`
- `equality(Check)`
- `escapes(Effect)`
- `excludes(Check)`
- `file_constant(Test, Value)`
- `identity_projection(Value, Value)`
- `immutable(Value)`
- `implies(Check, Check)`
- `independently_constrains(Check, Operation)`
- `interaction(Check)`
- `killed(Value)`
- `literal(Value)`
- `lost_oracle(Check, Check)`
- `member(Value)`
- `membership(Check)`
- `mock_setup(Operation)`
- `nonexact(Case)`
- `observable(Effect)`
- `observes_effect(Check, Operation)`
- `ordering(Check)`
- `overwrites(Operation, Value)`
- `paired(Check, Check)`
- `pattern(Check)`
- `positive_constant(Check)`
- `presence(Check)`
- `production(Operation)`
- `projects_from(Value, Value)`
- `pure(Operation)`
- `reachable(Check)`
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
- `scalar_projection(Operation, Value)`
- `shared_constant(Family)`
- `skipped(Test)`
- `successful(Path)`
- `text(Value)`
- `total(Operation)`
- `tracked_read(Value)`
- `transforms(Operation)`
- `truthiness(Check)`
- `used(Value)`
- `verifies_invocation(Check, Operation)`

## Witnesses and allowed subjects

- `case_matrix(Case, CasePair, Family)`
- `effect_trace(Operation, Effect)`
- `feasible_path(Path)`
- `implication(CheckPair)`
- `paired_slice(Value, Operation, Check, CheckPair)`
- `revision_pair(CasePair, Change, Check, Value)`
- `source_span(Check, Value, Operation, CheckPair)`
- `typed_value(Value, Check)`
