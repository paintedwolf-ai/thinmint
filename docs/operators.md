# Query vocabulary

Schema `thinmint.rules/v1` using `thinmint.vocab/v1`.

## Scopes

- `change`  after Test, before Test, change Change
- `family`  families []Family, family Family
- `table`  tables []Family
- `test`  test Test

## Types

- `Case`  checks []Check, operations []Operation
- `CasePair`  left Case, right Case
- `Change`  added []Check, after Test, before Test, losses []Loss, pairs []CasePair, removed []Check, values []Value
- `Check`  controls []Value, expected Value, message Value, operands []Value, regions []Region, slice Slice, subject Value
- `ConstraintObservation`  check Check, expected Value, operation Operation, result Value
- `Effect`  subject Value
- `Exit`  handler_checks []Check, region Region
- `Family`  cases []Case, pairs []CasePair
- `Loop`  checks []Check, element Value, sources []Value
- `LoopVisit`  iterations Count, loop Loop
- `Loss`  after []ConstraintObservation, before ConstraintObservation
- `Operation`  arguments []Value, configuration Operation, effects []Effect, observations []ConstraintObservation, results []Value, returned Value
- `Path`  assumptions []Operation, checks []Check, compared Value, constant Value, exits []Exit, guard Value, operations []Operation, regions []Region, visits []LoopVisit
- `Region`  checks []Check, exits []Exit, operations []Operation, parent Region
- `Slice`  leaves []Value, operations []Operation, values []Value
- `Test`  arguments []Value, checked_operations []Operation, checks []Check, constraints []ConstraintObservation, exits []Exit, loops []Loop, operations []Operation, patches []Operation, paths []Path, regions []Region, results []Value, subjects []Value, unknowns []Unknown, values []Value
- `Unknown`  call Operation, reach []Value
- `Value`  arguments []Value, dependencies []Value, iterable Value, origin Operation

## Operand choices

- `CheckVariant(always_true, discarded, expect_type, negated, output_only, pattern_message, snapshot)`
- `EffectSubstitute(omit_write)`
- `ExitKind(return, throw, fail, skip, break, continue)`
- `FamilySubstitute(argument, constant, empty, success)`
- `ObservationKind(execution, presence, type, cardinality, membership, projection, equality, relationship, effect)`
- `OperatorKind(equal, not_equal, present, variant, prefix, suffix, gt, ge, lt, le, truthy, falsy, contains, excludes, pattern, interaction, throws, constant, inert)`
- `QuantifierKind(all, any)`
- `RegionKind(body, branch, loop, handler, cleanup, helper, expected_failure, detached, uninvoked)`
- `ScalarSubstitute(argument, constant, empty, success)`
- `UnknownExtent(call, variable, construct, declaration)`

## Native facts

- `accepts(Test, Value, ScalarSubstitute)` — Modeled checks on the value still pass under the named scalar substitute (argument, constant, empty, success). (unknown when: candidate domain is unmodeled, non-literal, budget-bounded, or replay is inconclusive) [shown on: go, py]
- `accepts_after(Change, Value)` — Value passes all modeled checks in the revised test. (unknown when: revised constraints cannot be lowered or replayed) [shown on: go, py]
- `accepts_before(Change, Value)` — Value passes all modeled checks in the base revision of a changed test. (unknown when: base revision constraints cannot be lowered or replayed)
- `accepts_effect(Test, Operation, EffectSubstitute)` — Modeled checks still pass when the operation's side effect is omitted. (unknown when: effect observability or checks are incomplete) [shown on: go, py]
- `accepts_empty_collection(Test, Value)` — Modeled checks on a collection result still pass when the collection is empty ([]). (unknown when: collection checks cannot be lowered or replayed against [])
- `accepts_family(Family, FamilySubstitute)` — All cases in a test family still pass under one shared substitute. (unknown when: family constraints cannot be lowered or replayed) [shown on: go, py]
- `accepts_iteration(Test, Loop)` — Loop body checks still pass when the iterated collection is empty or constant. (unknown when: loop checks or iterable domain cannot be replayed) [shown on: go, py]
- `accepts_literal(Check, Value)` — Check passes when its subject is replaced by the given literal value. (unknown when: check or literal operand cannot be lowered or replayed) [shown on: go, py]
- `accepts_sequence(Test, Value)` — Modeled sequence checks still pass under a degenerate or reordered sequence. (unknown when: sequence constraints cannot be lowered or replayed) [shown on: go, py]
- `all_paths_exit_before(Test, Check)` — Every modeled control-flow path terminates via return, fail, skip, or uncaught throw before the check. (unknown when: body control flow is incomplete, no paths are modeled, any path is unknown, or a path gets to the check only if an unresolved call throws) [shown on: go, py]
- `alternatives(Test, Value)` — At least two distinct modeled values satisfy all checks on the value. (unknown when: constraints cannot be lowered or candidate budget is exhausted) [shown on: go, py]
- `always_truthy(Value)` — Value is statically always truthy (e.g. non-empty literal, function, or un-awaited coroutine). (unknown when: value is unknown)
- `ambient(Value)` — Value is an environment variable or platform flag, or is computed from one in the test. (unknown when: a call that the value comes from is not resolved, or the test may have set the variable) [shown on: go, py]
- `binary_operands(Check)` — Check has exactly two modeled operands. (unknown when: never) [shown on: go, py]
- `binds_caught(Check)` — Expected-failure check binds the caught failure value to a local variable for follow-up inspection. (unknown when: never)
- `block_region(Region)` — Region wraps a multi-statement expected-failure block (e.g., with-statement scope). (unknown when: never)
- `boolean(Value)` — Value has statically established boolean type. (unknown when: never) [shown on: go, py]
- `branch_supported(Path)` — The path needs no open branch decision or takes one side of a direct environment lookup. (unknown when: the path is incomplete or the branch outcome is unproven) [shown on: py]
- `calls_resolved(Test)` — Every call the test makes, and every call inside those, is resolved, so none can hide a check. (unknown when: any call is unresolved or only partly resolved, or a construct or declaration that can hide a call is opaque) [shown on: go, py]
- `check_kind(Check, ObservationKind)` — Check establishes the named observation kind (equality, presence, type, cardinality, membership, projection, relationship, effect). (unknown when: check is an unmodeled condition) [shown on: py]
- `check_operator(Check, OperatorKind)` — Check uses the named fine-grained operator (equal, not_equal, present, variant, prefix, suffix, gt, ge, lt, le, truthy, falsy, contains, excludes, pattern, interaction, throws, constant, inert). (unknown when: check is an unmodeled condition (except inert, which is false on real checks), or code that is not known may fail the test for the comparison) [shown on: go, py]
- `check_variant(Check, CheckVariant)` — Check carries the named static variant (always_true, discarded, negated, output_only, pattern_message, snapshot). (unknown when: never) [shown on: go, py]
- `checks_nothing_on(Test, Path)` — No check runs on the control-flow path. (unknown when: the path is unknown or merged, or an unknown call on it gets a value that a check could be about) [shown on: go, py]
- `collection(Value)` — Value is a lowered collection, array, or map literal expression. (unknown when: never) [shown on: go, py]
- `compatible_failure(Operation, Check)` — Operation can fail in a way compatible with the expected-failure check contract. (unknown when: typed failure contract or callee failure exits are unresolved) [shown on: go, py]
- `complementary(Check, Value)` — Branch guard is written as the direct negation of the check's equality, on the same operands in the same order. False means only that it is not written that way; the branch may still settle the check. (unknown when: check is unmodeled or guard/operand is unresolved) [shown on: go, py]
- `configured_value(Operation, Value)` — Value is the return value configured on a test double setup call. (unknown when: operation or configuration is unknown, arity is not 1, or either operand is non-literal) [shown on: py]
- `consistent(Test, Value, Value)` — Two values are simultaneously consistent with all modeled checks in the test. (unknown when: constraints on either value cannot be lowered or replayed) [shown on: go, py]
- `contains([]T, T)` — Collection contains the given graph node. (unknown when: collection is incomplete and element is not present) [shown on: go, py]
- `direct_observation(ConstraintObservation)` — Constraint observation inspects the operation's result directly rather than a derived field. (unknown when: never) [shown on: go, py]
- `direct_operands(Check)` — Check compares its subject and expected operands directly without wrapper projections. (unknown when: never) [shown on: go]
- `distinct_inputs(Case, Case)` — Two cases pass distinct literal inputs to their target operation. (unknown when: never) [shown on: go, py]
- `double_derived(Value)` — Value originates from an unconfigured auto-member test double. (unknown when: value or its producing operation is unknown) [shown on: py]
- `empty_value(Value)` — Literal value is empty ("", 0, false, or []). (unknown when: never) [shown on: go, py]
- `equality_branch(Path)` — Path guard compares a value for equality against a constant. (unknown when: guard expression is unmodeled or non-equality branch is ambiguous) [shown on: go, py]
- `error_result(Value)` — Value represents an error or exception return slot. (unknown when: never)
- `escapes(Effect)` — Side effect escapes the local test scope. (unknown when: never)
- `establishes(ConstraintObservation, ObservationKind)` — Constraint observation establishes the named observation kind on its target operation. (unknown when: never) [shown on: go, py]
- `exit_caught(Exit)` — Throw exit is intercepted by a matching exception handler region. (unknown when: never) [shown on: py]
- `exit_check(Exit, Check)` — Throw exit originated from the given assertion check. (unknown when: never) [shown on: py]
- `exit_kind(Exit, ExitKind)` — Control-flow exit transfers via the named kind (return, throw, fail, skip, break, continue). (unknown when: never) [shown on: go, py]
- `exit_within_check(Exit, Check)` — Exit span or an enclosing helper call-site span is lexically contained within the check's source span (source-span relation; does not prove same invocation). (unknown when: never)
- `explicit_failure(Test)` — A modeled path ends in the test's own explicit failure or uncaught throw statement, including one inside a resolved helper. (unknown when: body control flow is incomplete, no paths are modeled, or the test takes a value apart that may have another number of parts) [shown on: go, py]
- `fallible(Operation)` — Operation is not known total or mock setup, so it may raise or panic. (unknown when: never)
- `file_constant(Test, Value)` — A single constant satisfies the value's checks across the test file. (unknown when: constraints cannot be lowered or candidate budget is exhausted) [shown on: go, py]
- `flows_to(Value, Value)` — First value flows transitively to the second value within the bounded slice. (unknown when: flow passes only through an unresolved call, or the backward slice hits an unknown value or the 4096-node bound) [shown on: go, py]
- `has_controls(Check)` — Check is guarded by one or more control conditions. (unknown when: never) [shown on: go, py]
- `has_subject(Effect)` — Side effect targets a modeled subject value. (unknown when: never) [shown on: go, py]
- `has_subtests(Test)` — Test declaration registers nested subtests. (unknown when: never)
- `immutable(Value)` — Value is proven immutable (primitive, literal, or unmutated binding). (unknown when: aliasing or mutation cannot be ruled out) [shown on: go, py]
- `independent_expectation(ConstraintObservation)` — Constraint observation compares against an expectation independent of the operation's own result. (unknown when: expectation provenance is incomplete) [shown on: py]
- `independently_constrains(Check, Operation)` — Check constrains an operation's result independently of the compared expression. (unknown when: check or operation dataflow is incomplete) [shown on: go, py]
- `input_to(Value, Value)` — First value is read while computing the second, including as an argument of an unresolved call. (unknown when: backward slice hits an unknown value or the 4096-node bound) [shown on: go, py]
- `inspects_caught(Check, Check)` — First check depends on the caught failure value bound by the second expected-failure check. (unknown when: never)
- `item_iteration(Loop)` — Loop iterates over elements of a collection or iterable. (unknown when: never) [shown on: go, py]
- `iterated_membership(Operation, Loop)` — Loop checks membership of each iterated element against the operation's result. (unknown when: never) [shown on: go, py]
- `killed(Value)` — Binding is overwritten or reassigned before the check site. (unknown when: never) [shown on: go, py]
- `literal(Value)` — Value is a compile-time literal constant. (unknown when: never) [shown on: go, py]
- `lost_oracle(Check, Check)` — Revised check drops an equality or independent constraint present in the base check. (unknown when: check constraints cannot be lowered) [shown on: go, py]
- `mock_setup(Operation)` — Operation configures a test double, stub, or mock. (unknown when: never) [shown on: py]
- `modeled_check(Check)` — Check is lowered to a modeled non-inert assertion rather than an unmodeled condition. (unknown when: check is an unmodeled condition or inert) [shown on: go, py]
- `nonexact(Case)` — Case checks admit more than a single exact expected value. (unknown when: case constraints cannot be lowered) [shown on: go, py]
- `null_literal(Value)` — Value is a null/nil/None/undefined literal. (unknown when: never) [shown on: go]
- `number(Value)` — Value has statically established numeric type. (unknown when: never)
- `observations_complete(Operation)` — Every downstream use of the operation's result is modeled with no unresolved helper receiving it. (unknown when: an unresolved helper receives the operation's result or declaration has construct-wide unknowns) [shown on: go, py]
- `observes_effect(Check, Operation)` — Check observes state modified by the operation's side effect. (unknown when: effect target or check subject is unresolved)
- `on_modeled_path(Test, Check)` — Check executes on at least one modeled control-flow path before any construct unknown. (unknown when: body control flow is incomplete, no paths are modeled, or whether a path gets to the check is not known) [shown on: go, py]
- `parameterized(Test)` — Test is one parameterized row of a table or parametrized declaration. (unknown when: never)
- `possibly_empty_iterable(Value)` — Iterable value can be empty at runtime according to static iteration bounds. (unknown when: iterable cardinality is unmodeled) [shown on: go, py]
- `precedes_in_region(Exit, Check)` — Control-flow exit precedes the check within its region or an enclosing active region. (unknown when: check owner is missing) [shown on: go, py]
- `production(Operation)` — Operation calls production (non-test, non-helper) code. (unknown when: target identity is unresolved) [shown on: go, py]
- `production_value(Value)` — Value comes from the code under test: a call gave it or a module holds it, also if the test computed with it. (unknown when: a call that the value comes from is not resolved, or no source shows what a name stands for) [shown on: go, py]
- `pure(Operation)` — Operation has no modeled observable side effects. (unknown when: callee body or summary is unresolved) [shown on: go, py]
- `quantifier_kind(Value, QuantifierKind)` — Value is a universal or existential quantifier expression (all or any). (unknown when: value is unknown) [shown on: go, py]
- `region_contains(Region, Region)` — First region is a strict ancestor of the second region. (unknown when: never)
- `region_encloses(Region, Check)` — Region directly contains or encloses the check without crossing a handler or cleanup boundary. (unknown when: check owner is missing)
- `region_kind(Region, RegionKind)` — Region has the named structural kind (body, branch, loop, handler, cleanup, expected_failure, detached, uninvoked). (unknown when: a branch on what a recovered failure gives may run without one, or nothing says whether a function runs) [shown on: go, py]
- `replaces(Operation, Operation)` — First operation patches or replaces the target of the second operation. (unknown when: target resolution is incomplete) [shown on: py]
- `returned_expression(Operation, Value)` — Value matches the expression returned by the operation's summarized body. (unknown when: operation summary is unavailable) [shown on: go, py]
- `root_failure(Check)` — Expected-failure check binds a broad root failure type from its framework table without a message or pattern constraint. (unknown when: exception type argument binding is unresolved) [shown on: go, py]
- `same(T, T)` — Two graph nodes have identical canonical identity. (unknown when: one is what the other's place held before code that may have changed it) [shown on: go, py]
- `same_inputs(Operation, Operation)` — Two operations are invoked with statically equivalent arguments. (unknown when: arguments are unmodeled or non-comparable) [shown on: go, py]
- `same_operation(Case, Case)` — Two cases invoke the same target operation. (unknown when: never) [shown on: go, py]
- `same_setup(Case, Case)` — Two cases share identical setup steps. (unknown when: never) [shown on: go, py]
- `same_span(Check, Check)` — Both checks originate from the same non-empty source span (e.g. separate inlined invocations of the same assertion). (unknown when: never) [shown on: py]
- `same_spelling(Check)` — Both operands of a binary check have identical source spelling. (unknown when: never) [shown on: py]
- `same_state(Operation, Operation)` — Two operations execute under the same modeled receiver/setup state. (unknown when: intervening mutations or unresolved calls obscure state) [shown on: go, py]
- `same_target(Operation, Operation)` — Two operations resolve to the same callee symbol. (unknown when: either callee is unresolved) [shown on: go, py]
- `same_value(Value, Value)` — Both values denote the same statically known constant or binding. (unknown when: never) [shown on: go, py]
- `single_operand(Check)` — Check has exactly one modeled operand. (unknown when: never) [shown on: go, py]
- `size(Value)` — Value is the length or size projection of a collection or string. (unknown when: size projection receiver or standard binding cannot be established) [shown on: go, py]
- `skipped(Test)` — Test declaration is unconditionally marked skipped. (unknown when: never) [shown on: go, py]
- `testing_handle(Value)` — Value is a resolved framework testing handle parameter (such as *testing.T). (unknown when: never)
- `text(Value)` — Value has statically established text/string type. (unknown when: the value's type is not established) [shown on: go, py]
- `total(Operation)` — Operation is summarized as returning normally without throwing. (unknown when: callee body or summary is unresolved) [shown on: go, py]
- `true_literal(Value)` — Value is the boolean literal true. (unknown when: never) [shown on: py]
- `truncating_loop(Loop)` — Loop zips a dynamic iterable with another sequence without strict length enforcement. (unknown when: never) [shown on: py]
- `unconditional_exit(Exit)` — Control-flow exit executes unconditionally within its enclosing region. (unknown when: never)
- `unknown_extent(Unknown, UnknownExtent)` — Unknown entity affects the named scope extent (call, variable, construct, declaration). (unknown when: never) [shown on: go, py]
- `unknown_reaches(Unknown, Value)` — Unknown entity reaches the given value directly or through value flow. (unknown when: unknown has construct or declaration extent, or target value flow is incomplete)
- `weak_part(ConstraintObservation)` — Constraint observation says only presence, type or size of a part of the operation's result. (unknown when: never)
- `wide_tolerance(Test, Check)` — Approximate numeric check uses a tolerance wide enough to admit zero or an input argument. (unknown when: tolerance or subject value cannot be evaluated) [shown on: go, py]

## Witnesses and allowed subjects

- `case_matrix(Case, CasePair, Family)`
- `effect_trace(Operation, Effect)`
- `feasible_path(Path)`
- `observation_trace(ConstraintObservation)`
- `paired_slice(Value, Operation, Check)`
- `revision_pair(Loss, CasePair, Change, Check, Value)`
- `source_span(Check, Value, Operation)`
- `typed_value(Loop, Value, Check)`
