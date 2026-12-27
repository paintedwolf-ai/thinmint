# Query vocabulary

Schema `thinmint.rules/v1` using `thinmint.vocab/v1`.

## Scopes

- `change`  after Test, before Test, change Change
- `test`  test Test

## Types

- `CasePair`
- `Change`  added []Check, after Test, before Test, losses []Loss, pairs []CasePair, removed []Check, values []Value
- `Check`  expected Value, message Value, operands []Value, regions []Region, slice Slice, subject Value
- `ConstraintObservation`  check Check, expected Value, operation Operation, result Value
- `Effect`  subject Value
- `Exit`  handler_checks []Check, region Region
- `Loop`  checks []Check, element Value
- `LoopVisit`  iterations Count, loop Loop
- `Loss`  after []ConstraintObservation, before ConstraintObservation
- `Operation`  arguments []Value, effects []Effect, observations []ConstraintObservation, results []Value, returned Value
- `Path`  assumptions []Operation, checks []Check, compared Value, constant Value, exits []Exit, guard Value, guard_input Value, operations []Operation, regions []Region, visits []LoopVisit
- `Region`  checks []Check, exits []Exit, operations []Operation, parent Region
- `Slice`  leaves []Value, operations []Operation, values []Value
- `Test`  arguments []Value, caught_checks []Check, checked_operations []Operation, checks []Check, constraints []ConstraintObservation, exits []Exit, loops []Loop, operations []Operation, paths []Path, regions []Region, results []Value, subjects []Value, unknowns []Unknown, values []Value
- `Unknown`  call Operation, reach []Value
- `Value`  arguments []Value, dependencies []Value, iterable Value, origin Operation

## Operand choices

- `CheckVariant(always_true, negated, same_value)`
- `ExitKind(return, throw, fail, skip, break, continue)`
- `ObservationKind(execution, presence, type, cardinality, membership, projection, equality, relationship, effect)`
- `OperatorKind(equal, not_equal, identity, present, variant, prefix, suffix, gt, ge, lt, le, truthy, falsy, contains, excludes, pattern, interaction, throws, constant, inert)`
- `QuantifierKind(all, any)`
- `RegionKind(body, branch, loop, handler, cleanup, helper, expected_failure, detached, uninvoked)`
- `ScalarSubstitute(argument, constant, empty, success)`
- `UnknownExtent(call, variable, construct, declaration)`

## Native facts

- `accepts(Test, Value, ScalarSubstitute)` — Modeled checks on the value still pass under the named scalar substitute (argument, constant, empty, success). (unknown when: candidate domain is unmodeled, non-literal, budget-bounded, or replay is inconclusive) [shown on: go, js, py, rs, ts, tsx]
- `accepts_after(Change, Value)` — Value passes all modeled checks in the revised test. (unknown when: revised constraints cannot be lowered or replayed) [shown on: go, js, py, rs, ts, tsx]
- `accepts_before(Change, Value)` — Value passes all modeled checks in the base revision of a changed test. (unknown when: base revision constraints cannot be lowered or replayed)
- `accepts_empty_collection(Test, Value)` — Modeled checks on a collection result still pass when the collection is empty ([]). (unknown when: collection checks cannot be lowered or replayed against [])
- `accepts_iteration(Test, Loop)` — The modeled checks admit the same return value on every iteration for a call whose input depends on the loop element. (unknown when: a common return value cannot be proved across the checks and uses) [shown on: go, js, py, rs, ts, tsx]
- `accepts_literal(Check, Value)` — Check passes when its subject is replaced by the given literal value. (unknown when: check or literal operand cannot be lowered or replayed) [shown on: go, py]
- `all_paths_exit_before(Test, Check)` — Every modeled control-flow path terminates via return, fail, skip, or uncaught throw before the check. (unknown when: body control flow is incomplete, no paths are modeled, any path is unknown, or a path gets to the check only if an unresolved call throws) [shown on: go, py]
- `binary_operands(Check)` — Check has exactly two modeled operands. (unknown when: the operand list is incomplete) [shown on: go, py, rs]
- `binds_caught(Check)` — Expected-failure check binds the caught failure value to a local variable for follow-up inspection. (unknown when: never) [shown on: py]
- `boolean(Value)` — Value has statically established boolean type. (unknown when: the type is unknown or a numeric declaration also permits booleans) [shown on: go, py]
- `branches_decided(Path)` — The path requires no unresolved branch choice. (unknown when: the path is incomplete or the branch outcome is unproven) [shown on: js, py, ts, tsx]
- `calls_resolved(Test)` — Every call the test makes, and every call inside those, is resolved, so none can hide a check. (unknown when: any call is unresolved or only partly resolved, or a construct or declaration that can hide a call is opaque)
- `check_kind(Check, ObservationKind)` — Check establishes the named observation kind (equality, presence, type, cardinality, membership, projection, relationship, effect). (unknown when: check is an unmodeled condition) [shown on: py]
- `check_operator(Check, OperatorKind)` — Check uses the named fine-grained operator (equal, not_equal, identity, present, variant, prefix, suffix, gt, ge, lt, le, truthy, falsy, contains, excludes, pattern, interaction, throws, constant, inert). (unknown when: check is an unmodeled condition and the requested operator is not inert) [shown on: go, js, py, rs, ts, tsx]
- `check_variant(Check, CheckVariant)` — Check carries the named variant (always_true, negated, same_value). SameValue identifies the comparison without proving its outcome. (unknown when: never) [shown on: go, js, py, ts, tsx]
- `checks_nothing_on(Test, Path)` — No check runs on the control-flow path. (unknown when: the path is unknown or merged, or an unknown call on it gets a value that a check could be about) [shown on: go, js, py, rs, ts, tsx]
- `collection(Value)` — Value is a lowered collection, array, or map literal expression. (unknown when: the value is marked unknown) [shown on: go, js, py, ts, tsx]
- `compatible_failure(Operation, Check)` — Operation can fail in a way compatible with the expected-failure check contract. (unknown when: typed failure contract or callee failure exits are unresolved) [shown on: go, js, py, rs, ts, tsx]
- `consistent(Test, Value, Value)` — Two values are simultaneously consistent with all modeled checks in the test. (unknown when: constraints on either value cannot be lowered or replayed) [shown on: go, js, py, rs, ts, tsx]
- `constraint_kind(ConstraintObservation, ObservationKind)` — Names the direct constraint or an independent shape constraint on a part, without validating an alternative. (unknown when: the observation is uncertain or a constructor tag needs a variant-specific value) [shown on: go, js, py, ts, tsx]
- `contains([]T, T)` — Collection contains the given graph node. (unknown when: collection is incomplete and element is not present) [shown on: go, js, py, rs, ts, tsx]
- `direct_observation(ConstraintObservation)` — Constraint observation inspects the operation's result directly rather than a derived field. (unknown when: never)
- `direct_operands(Check)` — Check compares its subject and expected operands directly without wrapper projections. (unknown when: the operand list is incomplete or the original expressions cannot be paired with the modeled operands) [shown on: go, js, rs, ts, tsx]
- `empty_value(Value)` — Literal is an empty string, zero or false. (unknown when: the value is marked unknown) [shown on: go, py, rs]
- `equality_branch(Path)` — Path guard compares a value for equality against a constant. (unknown when: guard expression is unmodeled or non-equality branch is ambiguous) [shown on: go, js, py, rs, ts, tsx]
- `error_result(Value)` — Value occupies a Go result slot declared as error. (unknown when: the value is marked unknown)
- `establishes(ConstraintObservation, ObservationKind)` — Constraint observation establishes the named observation kind on its target operation. (unknown when: never) [shown on: go, js, py, ts, tsx]
- `exit_caught(Exit)` — An exit is intercepted before it escapes. (unknown when: a test or region exit can be intercepted on a path) [shown on: js, py, ts, tsx]
- `exit_caught_outside_expectation(Exit)` — An exit is intercepted without satisfying an expected-failure check. A handler may still verify or rethrow it. (unknown when: a test or region exit can be intercepted on a path) [shown on: js, py, ts, tsx]
- `exit_check(Exit, Check)` — Throw exit originated from the given assertion check. (unknown when: never) [shown on: js, py, ts, tsx]
- `exit_kind(Exit, ExitKind)` — Control-flow exit transfers via the named kind (return, throw, fail, skip, break, continue). (unknown when: never) [shown on: go, js, py, rs, ts, tsx]
- `exit_within_check(Exit, Check)` — Exit span or an enclosing helper call-site span is lexically contained within the check's source span (source-span relation; does not prove same invocation). (unknown when: never)
- `fallible(Operation)` — Operation may raise or panic. The model excludes total calls and test setup. (unknown when: never)
- `flows_to(Value, Value)` — First value flows transitively to the second value within the bounded slice. (unknown when: flow passes only through an unresolved call, or the backward slice hits an unknown value or the 4096-node bound) [shown on: go, js, py, rs, ts, tsx]
- `guard_conflict(Check, Path)` — A direct scalar check conflicts with the selected side of a path guard. (unknown when: the condition or direct comparison cannot be evaluated) [shown on: go, py]
- `has_controls(Check)` — Check is guarded by one or more control conditions. (unknown when: never) [shown on: go, py]
- `has_subject(Effect)` — Side effect targets a modeled subject value. (unknown when: never)
- `independently_constrains(Check, Operation)` — Check constrains an operation's result independently of the compared expression. (unknown when: check or operation dataflow is incomplete) [shown on: go, py]
- `input_to(Value, Value)` — First value is read while computing the second, including as an argument of an unresolved call. (unknown when: backward slice hits an unknown value or the 4096-node bound) [shown on: go, js, py, rs, ts, tsx]
- `inspects_caught(Check, Check)` — First check depends on the caught failure value bound by the second expected-failure check. (unknown when: never) [shown on: py]
- `item_iteration(Loop)` — Loop iterates over elements of a collection or iterable. (unknown when: never) [shown on: go, js, py, ts, tsx]
- `iterated_membership(Operation, Loop)` — The operation looks up membership in the same collection the loop iterates. (unknown when: the lookup or iterated collection is unresolved) [shown on: go, py]
- `killed(Value)` — Binding is overwritten or reassigned before the check site. (unknown when: the value is marked unknown) [shown on: go, js, py, rs, ts, tsx]
- `literal(Value)` — Value is a known text, numeric or boolean literal, even when its value cannot be replayed. (unknown when: the value is marked unknown) [shown on: go, js, py, rs, ts, tsx]
- `lost_oracle(Check, Check)` — Revised check drops an equality or independent constraint present in the base check. (unknown when: check constraints cannot be lowered) [shown on: go, js, py, rs, ts, tsx]
- `matching_literals(Check)` — The two operands denote matching scalar literals. Ordinary equality permits equivalent integer and real values. (unknown when: the operands are incomplete or lack known scalar values or comparable numeric categories) [shown on: go, js, py, rs, ts, tsx]
- `modeled_check(Check)` — Check is lowered to a modeled non-inert assertion rather than an unmodeled condition. (unknown when: check is an unmodeled condition or inert) [shown on: go, js, py, rs, ts, tsx]
- `null_literal(Value)` — Value is a null/nil/None/undefined literal. (unknown when: the value is marked unknown) [shown on: go]
- `number(Value)` — Value has statically established numeric type. (unknown when: the value's type is not established)
- `observations_complete(Operation)` — Every downstream use of the operation's result is modeled with no unresolved helper receiving it. (unknown when: an unresolved helper receives the operation's result or declaration has construct-wide unknowns) [shown on: go, js, py, rs, ts, tsx]
- `observes_effect(Check, Operation)` — Check observes state modified by the operation's side effect. (unknown when: effect target or check subject is unresolved)
- `on_modeled_path(Test, Check)` — At least one modeled path reaches the check without relying on an uncertain control transfer. (unknown when: body control flow is incomplete, no paths are modeled, or whether a path gets to the check is not known) [shown on: go, js, py, rs, ts, tsx]
- `opposite_branches(Path, Path)` — Two paths take opposite sides of the same single condition. (unknown when: either path has no single guard or is incomplete) [shown on: go, js, py, rs, ts, tsx]
- `parameterized(Test)` — Test is one parameterized row of a table or parametrized declaration. (unknown when: never)
- `possibly_empty_iterable(Value)` — Iterable value can be empty at runtime according to static iteration bounds. (unknown when: iterable cardinality is unmodeled) [shown on: go, py]
- `precedes_in_region(Exit, Check)` — Control-flow exit precedes the check within its region or an enclosing active region. (unknown when: check owner is missing) [shown on: go, js, py, rs, ts, tsx]
- `production(Operation)` — Operation calls production (non-test, non-helper) code. (unknown when: target identity is unresolved) [shown on: go, js, py, rs, ts, tsx]
- `production_value(Value)` — Value comes from the code under test: a call gave it or a module holds it, also if the test computed with it. (unknown when: a call that the value comes from is not resolved, or no source shows what a name stands for) [shown on: go, js, py, rs, ts, tsx]
- `pure(Operation)` — Operation has no modeled observable side effects. (unknown when: callee body or summary is unresolved) [shown on: go, js, py, rs, ts, tsx]
- `quantifier_kind(Value, QuantifierKind)` — Value is a universal or existential quantifier expression (all or any). (unknown when: value is unknown) [shown on: go, py]
- `region_contains(Region, Region)` — First region is a strict ancestor of the second region. (unknown when: never)
- `region_kind(Region, RegionKind)` — Region has the named structural kind (body, branch, loop, handler, cleanup, expected_failure, detached, uninvoked). (unknown when: a branch on what a recovered failure gives may run without one, or nothing says whether a function runs) [shown on: go, js, py, rs, ts, tsx]
- `returned_expression(Operation, Value)` — Value matches the expression returned by the operation's summarized body. (unknown when: the summary or scalar expression is incomplete, unmodeled or mixes incompatible numeric categories in arithmetic) [shown on: go, js, py, rs, ts, tsx]
- `root_failure(Check)` — Expected-failure check binds a broad root failure type from its framework table without a message or pattern constraint. (unknown when: exception type argument binding is unresolved) [shown on: go, js, py, rs, ts, tsx]
- `same(T, T)` — Two graph nodes have identical canonical identity. (unknown when: one is what the other's place held before code that may have changed it) [shown on: go, js, py, rs, ts, tsx]
- `same_binding(Check)` — Both operands of a binary check are names bound to the same declaration. (unknown when: the operands are incomplete, the source pair is unavailable or either name lacks a binding) [shown on: go, js, py, rs, ts, tsx]
- `same_inputs(Operation, Operation)` — Two operations are invoked with statically equivalent arguments. (unknown when: arguments are unmodeled or non-comparable) [shown on: go, js, py, rs, ts, tsx]
- `same_span(Check, Check)` — Both checks originate from the same non-empty source span (e.g. separate inlined invocations of the same assertion). (unknown when: never) [shown on: py]
- `same_state(Operation, Operation)` — Two operations execute under the same modeled receiver/setup state. (unknown when: intervening mutations or unresolved calls obscure state) [shown on: go, js, py, rs, ts, tsx]
- `same_target(Operation, Operation)` — Two operations resolve to the same callee symbol. (unknown when: either callee is unresolved or the calls are not known to belong to the same snapshot) [shown on: go, js, py, rs, ts, tsx]
- `single_operand(Check)` — Check has exactly one modeled operand. (unknown when: the operand list is incomplete) [shown on: go, py]
- `size(Value)` — Value is the length or size projection of a collection or string. (unknown when: size projection receiver or standard binding cannot be established) [shown on: go, py]
- `skipped(Test)` — The runner skips the test or every modeled path skips it. (unknown when: a skip is conditional or path analysis cannot settle it) [shown on: go, js, py, rs, ts, tsx]
- `text(Value)` — Value has statically established text/string type. (unknown when: the value's type is not established) [shown on: go, js, py, rs, ts, tsx]
- `total(Operation)` — Operation is summarized as returning normally without throwing. (unknown when: callee body or summary is unresolved) [shown on: go, js, py, rs, ts, tsx]
- `true_literal(Value)` — Value is the boolean literal true. (unknown when: the value is marked unknown) [shown on: py]
- `truthy_object(Value)` — The value is an object, function or asynchronous handle whose construction guarantees truth independently of production results. Literal truth is separate. (unknown when: value is unknown)
- `unknown_extent(Unknown, UnknownExtent)` — Unknown entity affects the named scope extent (call, variable, construct, declaration). (unknown when: never) [shown on: go, js, py, rs, ts, tsx]
- `unknown_hides_check(Unknown)` — An unresolved call or binding can hide a check through a callback or a value it reaches. (unknown when: never) [shown on: go, js, py, rs, ts, tsx]
- `unknown_reaches(Unknown, Value)` — Unknown entity reaches the given value directly or through value flow. (unknown when: unknown has construct or declaration extent, or target value flow is incomplete)

## Witnesses and allowed subjects

- `effect_trace(Operation, Effect)`
- `feasible_path(Path, Check)`
- `observation_trace(ConstraintObservation)`
- `paired_slice(Value, Operation, Check)`
- `revision_pair(Loss, CasePair, Change, Check, Value)`
- `source_span(Check, Value, Operation)`
- `typed_value(Loop, Value, Check)`
