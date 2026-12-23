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
- `Exit`  region Region
- `Family`  cases []Case, pairs []CasePair
- `FlowEdge`  from Value, to Value
- `Loop`  checks []Check, element Value, sources []Value
- `LoopVisit`  iterations Count, loop Loop
- `Loss`  after []ConstraintObservation, before ConstraintObservation
- `Operation`  arguments []Value, configuration Operation, effects []Effect, observations []ConstraintObservation, results []Value, returned Value
- `Path`  assumptions []Operation, checks []Check, compared Value, constant Value, exits []Exit, guard Value, operations []Operation, regions []Region, visits []LoopVisit
- `Region`  checks []Check, exits []Exit, operations []Operation, parent Region
- `Slice`  leaves []Value, operations []Operation, values []Value
- `Test`  arguments []Value, checked_operations []Operation, checks []Check, constraints []ConstraintObservation, exits []Exit, flows []FlowEdge, loops []Loop, operations []Operation, patches []Operation, paths []Path, regions []Region, results []Value, subjects []Value, unknowns []Unknown, values []Value
- `Unknown`  call Operation, reach []Value
- `Value`  arguments []Value, dependencies []Value, double Value, iterable Value, origin Operation

## Operand choices

- `CheckVariant(always_true, discarded, expect_type, negated, output_only, pattern_message, snapshot)`
- `EffectSubstitute(omit_write)`
- `ExitKind(return, throw, fail, skip, break, continue)`
- `FamilySubstitute(argument, constant, empty, success)`
- `FlowKind(def_use, arg_param, receiver_member, result_consumer)`
- `ObservationKind(execution, presence, type, cardinality, membership, projection, equality, relationship, effect)`
- `OperatorKind(equal, not_equal, present, variant, prefix, suffix, gt, ge, lt, le, truthy, falsy, contains, excludes, pattern, interaction, throws, constant, inert)`
- `QuantifierKind(all, any)`
- `RecordKind(arguments, count)`
- `RegionKind(body, branch, loop, handler, cleanup, helper, expected_failure, detached, uninvoked)`
- `ScalarSubstitute(argument, constant, empty, success)`
- `UnknownExtent(call, variable, construct, declaration)`

## Native facts

- `accepts(Test, Value, ScalarSubstitute)` — Modeled checks on the value still pass under the named scalar substitute (argument, constant, empty, success). (unknown when: candidate domain is unmodeled, non-literal, budget-bounded, or replay is inconclusive) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `accepts_after(Change, Value)` — Value passes all modeled checks in the revised test. (unknown when: revised constraints cannot be lowered or replayed) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `accepts_before(Change, Value)` — Value passes all modeled checks in the base revision of a changed test. (unknown when: base revision constraints cannot be lowered or replayed) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `accepts_effect(Test, Operation, EffectSubstitute)` — Modeled checks still pass when the operation's side effect is omitted. (unknown when: effect observability or checks are incomplete) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `accepts_empty_collection(Test, Value)` — Modeled checks on a collection result still pass when the collection is empty ([]). (unknown when: collection checks cannot be lowered or replayed against []) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `accepts_family(Family, FamilySubstitute)` — All cases in a test family still pass under one shared substitute. (unknown when: family constraints cannot be lowered or replayed) [surfaces: go, py, js, ts, tsx, java, kt, cs, rb, php, swift, cpp]
- `accepts_iteration(Test, Loop)` — Loop body checks still pass when the iterated collection is empty or constant. (unknown when: loop checks or iterable domain cannot be replayed) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `accepts_literal(Check, Value)` — Check passes when its subject is replaced by the given literal value. (unknown when: check or literal operand cannot be lowered or replayed) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `accepts_sequence(Test, Value)` — Modeled sequence checks still pass under a degenerate or reordered sequence. (unknown when: sequence constraints cannot be lowered or replayed) [surfaces: go, py, js, ts, tsx, rs, rb]
- `all_paths_exit_before(Test, Check)` — Every modeled control-flow path terminates via return, fail, skip, or uncaught throw before the check. (unknown when: body control flow is incomplete, no paths are modeled, any path is unknown, or a path gets to the check only if an unresolved call throws) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `alternatives(Test, Value)` — At least two distinct modeled values satisfy all checks on the value. (unknown when: constraints cannot be lowered or candidate budget is exhausted) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `always_taken(Test, Path)` — Each run of the test takes the control-flow path, because no other path exists. Never false. (unknown when: another path of the test exists, or the path is unknown or merged) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `always_truthy(Value)` — Value is statically always truthy (e.g. non-empty literal, function, or un-awaited coroutine). (unknown when: value is unknown) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `ambient(Value)` — Value reads an ambient environment variable or platform flag. (unknown when: an unresolved call gave the value) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, cpp]
- `binary_operands(Check)` — Check has exactly two modeled operands. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `binds_caught(Check)` — Expected-failure check binds the caught failure value to a local variable for follow-up inspection. (unknown when: never) [surfaces: py, js, ts, tsx, rs]
- `block_region(Region)` — Region wraps a multi-statement expected-failure block (e.g., with-statement scope). (unknown when: never) [surfaces: py]
- `boolean(Value)` — Value has statically established boolean type. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `calls_resolved(Test)` — Every call the test makes, and every call inside those, is resolved, so none can hide a check. (unknown when: any call is unresolved or only partly resolved, or a construct or declaration that can hide a call is opaque) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `check_kind(Check, ObservationKind)` — Check establishes the named observation kind (equality, presence, type, cardinality, membership, projection, relationship, effect). (unknown when: check is an unmodeled condition) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `check_operator(Check, OperatorKind)` — Check uses the named fine-grained operator (equal, not_equal, present, variant, prefix, suffix, gt, ge, lt, le, truthy, falsy, contains, excludes, pattern, interaction, throws, constant, inert). (unknown when: check is an unmodeled condition (except inert, which is false on real checks), or code that is not known may fail the test for the comparison) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `check_variant(Check, CheckVariant)` — Check carries the named static variant (always_true, discarded, negated, output_only, pattern_message, snapshot). (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `checks_nothing_on(Test, Path)` — No check runs on the control-flow path. (unknown when: the path is unknown or merged, or an unknown call on it gets a value that a check could be about) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `collection(Value)` — Value is a lowered collection, array, or map literal expression. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, cs, rb, php, swift, cpp]
- `compatible_failure(Operation, Check)` — Operation can fail in a way compatible with the expected-failure check contract. (unknown when: typed failure contract or callee failure exits are unresolved) [surfaces: py, js, ts, tsx, rs]
- `complementary(Check, Value)` — Branch guard is written as the direct negation of the check's equality, on the same operands in the same order. False means only that it is not written that way; the branch may still settle the check. (unknown when: check is unmodeled or guard/operand is unresolved) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `configured_value(Operation, Value)` — Value is the return value configured on a test double setup call. (unknown when: operation or configuration is unknown, arity is not 1, or either operand is non-literal) [surfaces: py, js, ts, tsx]
- `consistent(Test, Value, Value)` — Two values are simultaneously consistent with all modeled checks in the test. (unknown when: constraints on either value cannot be lowered or replayed) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `contains([]T, T)` — Collection contains the given graph node. (unknown when: collection is incomplete and element is not present) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `direct_observation(ConstraintObservation)` — Constraint observation inspects the operation's result directly rather than a derived field. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `direct_operands(Check)` — Check compares its subject and expected operands directly without wrapper projections. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `distinct_inputs(Case, Case)` — Two cases pass distinct literal inputs to their target operation. (unknown when: never) [surfaces: go, py, js, ts, tsx, java, kt, cs, rb, php, swift, cpp]
- `double_derived(Value)` — Value originates from an unconfigured auto-member test double. (unknown when: value or its producing operation is unknown) [surfaces: py, rb]
- `empty_value(Value)` — Literal value is empty ("", 0, false, or []). (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `equality_branch(Path)` — Path guard compares a value for equality against a constant. (unknown when: guard expression is unmodeled or non-equality branch is ambiguous) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `error_result(Value)` — Value represents an error or exception return slot. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `escapes(Effect)` — Side effect escapes the local test scope. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `establishes(ConstraintObservation, ObservationKind)` — Constraint observation establishes the named observation kind on its target operation. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `exit_caught(Exit)` — Throw exit is intercepted by a matching exception handler region. (unknown when: never) [surfaces: py, js, ts, tsx, java, kt, cs, rb, php, swift, cpp]
- `exit_check(Exit, Check)` — Throw exit originated from the given assertion check. (unknown when: never) [surfaces: py, js, ts, tsx, java, kt, cs, rb, php]
- `exit_kind(Exit, ExitKind)` — Control-flow exit transfers via the named kind (return, throw, fail, skip, break, continue). (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `explicit_failure(Test)` — A modeled path ends in the test's own explicit failure or uncaught throw statement, including one inside a resolved helper. (unknown when: body control flow is incomplete, no paths are modeled, or the test takes a value apart that may have another number of parts) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `fallible(Operation)` — Operation is not known total or mock setup, so it may raise or panic. (unknown when: never) [surfaces: py, js, ts, tsx, rs]
- `file_constant(Test, Value)` — A single constant satisfies the value's checks across the test file. (unknown when: constraints cannot be lowered or candidate budget is exhausted) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `flow_kind(FlowEdge, FlowKind)` — Direct value-flow edge has the named kind (def_use, arg_param: actual argument to call site, receiver_member, result_consumer). (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `flows_to(Value, Value)` — First value flows transitively to the second value within the bounded slice. (unknown when: flow passes only through an unresolved call, or the backward slice hits an unknown value or the 4096-node bound) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `has_controls(Check)` — Check is guarded by one or more control conditions. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `has_subject(Effect)` — Side effect targets a modeled subject value. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `has_subtests(Test)` — Test declaration registers nested subtests. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `immutable(Value)` — Value is proven immutable (primitive, literal, or unmutated binding). (unknown when: aliasing or mutation cannot be ruled out) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `independent_expectation(ConstraintObservation)` — Constraint observation compares against an expectation independent of the operation's own result. (unknown when: expectation provenance is incomplete) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `independently_constrains(Check, Operation)` — Check constrains an operation's result independently of the compared expression. (unknown when: check or operation dataflow is incomplete) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `input_to(Value, Value)` — First value is read while computing the second, including as an argument of an unresolved call. (unknown when: backward slice hits an unknown value or the 4096-node bound) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `inspects_caught(Check, Check)` — First check depends on the caught failure value bound by the second expected-failure check. (unknown when: never) [surfaces: py, js, ts, tsx, rs]
- `item_iteration(Loop)` — Loop iterates over elements of a collection or iterable. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `iterated_membership(Operation, Loop)` — Loop checks membership of each iterated element against the operation's result. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs]
- `killed(Value)` — Binding is overwritten or reassigned before the check site. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `literal(Value)` — Value is a compile-time literal constant. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `lost_oracle(Check, Check)` — Revised check drops an equality or independent constraint present in the base check. (unknown when: check constraints cannot be lowered) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `mock_setup(Operation)` — Operation configures a test double, stub, or mock. (unknown when: never) [surfaces: py, js, ts, tsx, java, kt, cs, rb, php, cpp]
- `modeled_check(Check)` — Check is lowered to a modeled non-inert assertion rather than an unmodeled condition. (unknown when: check is an unmodeled condition or inert) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `multi_failure_exit(Operation)` — Resolved callee of the operation contains at least two distinct failure exit sites. (unknown when: never) [surfaces: py, js, ts, tsx, rs]
- `nonexact(Case)` — Case checks admit more than a single exact expected value. (unknown when: case constraints cannot be lowered) [surfaces: go, py, js, ts, tsx, java, kt, cs, rb, php, swift, cpp]
- `null_literal(Value)` — Value is a null/nil/None/undefined literal. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `number(Value)` — Value has statically established numeric type. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `observations_complete(Operation)` — Every downstream use of the operation's result is modeled with no unresolved helper receiving it. (unknown when: an unresolved helper receives the operation's result or declaration has construct-wide unknowns) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `observes_effect(Check, Operation)` — Check observes state modified by the operation's side effect. (unknown when: effect target or check subject is unresolved) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `occurs(Test, Path)` — Each run on which the test passes takes the control-flow path. Never false. (unknown when: another path of the test can pass, or the path is unknown or merged) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `on_modeled_path(Test, Check)` — Check executes on at least one modeled control-flow path before any construct unknown. (unknown when: body control flow is incomplete, no paths are modeled, or whether a path gets to the check is not known) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `possibly_empty_iterable(Value)` — Iterable value can be empty at runtime according to static iteration bounds. (unknown when: iterable cardinality is unmodeled) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `precedes_in_region(Exit, Check)` — Control-flow exit precedes the check within its region or an enclosing active region. (unknown when: check owner is missing) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `production(Operation)` — Operation calls production (non-test, non-helper) code. (unknown when: target identity is unresolved) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `production_value(Value)` — Value comes from the code under test: a call gave it or a module holds it, also if the test computed with it. (unknown when: a call that the value comes from is not resolved, or no source shows what a name stands for) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `pure(Operation)` — Operation has no modeled observable side effects. (unknown when: callee body or summary is unresolved) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `quantifier_kind(Value, QuantifierKind)` — Value is a universal or existential quantifier expression (all or any). (unknown when: value is unknown) [surfaces: go, py, js, ts, tsx, rs]
- `records(Value, RecordKind)` — Value is what a test double recorded of its calls: the arguments that it got, or only whether and how often it was called. (unknown when: no table says which of them the member holds) [surfaces: py, js, ts, tsx, java, kt, cs, rb, php, cpp]
- `region_encloses(Region, Check)` — Region directly contains or encloses the check without crossing a handler or cleanup boundary. (unknown when: check owner is missing) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `region_kind(Region, RegionKind)` — Region has the named structural kind (body, branch, loop, handler, cleanup, expected_failure, detached, uninvoked). (unknown when: a branch on what a recovered failure gives may run without one, or nothing says whether a function runs) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `replaces(Operation, Operation)` — First operation patches or replaces what the second operation calls, and the test or a helper of it makes that call. A call that production code makes is not one of them. (unknown when: target resolution is incomplete) [surfaces: py, js, ts, tsx]
- `returned_expression(Operation, Value)` — Value matches the expression returned by the operation's summarized body. (unknown when: operation summary is unavailable) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `root_failure(Check)` — Expected-failure check binds a broad root failure type from its framework table without a message or pattern constraint. (unknown when: exception type argument binding is unresolved) [surfaces: py, js, ts, tsx, rs]
- `same(T, T)` — Two graph nodes have identical canonical identity. (unknown when: one is what the other's place held before code that may have changed it) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `same_inputs(Operation, Operation)` — Two operations are invoked with statically equivalent arguments. (unknown when: arguments are unmodeled or non-comparable) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `same_operation(Case, Case)` — Two cases invoke the same target operation. (unknown when: never) [surfaces: go, py, js, ts, tsx, java, kt, cs, rb, php, swift, cpp]
- `same_recording(Value, Value)` — First double recording observes the same call of the same double as the second recording. (unknown when: either value is not a recording or multiple distinct operations reached the double) [surfaces: py, js, ts, tsx, java, kt, cs, rb, php, cpp]
- `same_setup(Case, Case)` — Two cases share identical setup steps. (unknown when: never) [surfaces: go, py, js, ts, tsx, java, kt, cs, rb, php, swift, cpp]
- `same_spelling(Check)` — Both operands of a binary check have identical source spelling. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `same_state(Operation, Operation)` — Two operations execute under the same modeled receiver/setup state. (unknown when: intervening mutations or unresolved calls obscure state) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `same_target(Operation, Operation)` — Two operations resolve to the same callee symbol. (unknown when: either callee is unresolved) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `same_value(Value, Value)` — Both values denote the same statically known constant or binding. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `settled(Region)` — Detached region is explicitly awaited, joined, or settled before the test exits. (unknown when: channel aliasing, unmodeled synchronization, or audit budget prevents proving whether the region settles) [surfaces: go, js, ts, tsx]
- `single_operand(Check)` — Check has exactly one modeled operand. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `size(Value)` — Value is the length or size projection of a collection or string. (unknown when: size projection receiver or standard binding cannot be established) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `skipped(Test)` — Test declaration is unconditionally marked skipped. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `testing_handle(Value)` — Value is a resolved framework testing handle parameter (such as *testing.T). (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `text(Value)` — Value has statically established text/string type. (unknown when: the value's type is not established) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `total(Operation)` — Operation is summarized as returning normally without throwing. (unknown when: callee body or summary is unresolved) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `true_literal(Value)` — Value is the boolean literal true. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `truncating_loop(Loop)` — Loop zips a dynamic iterable with another sequence without strict length enforcement. (unknown when: never) [surfaces: py]
- `unconditional_exit(Exit)` — Control-flow exit executes unconditionally within its enclosing region. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `unknown_extent(Unknown, UnknownExtent)` — Unknown entity affects the named scope extent (call, variable, construct, declaration). (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `unknown_reaches(Unknown, Value)` — Unknown entity reaches the given value directly or through value flow. (unknown when: unknown has construct or declaration extent, or target value flow is incomplete) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `weak_part(ConstraintObservation)` — Constraint observation says only presence, type or size of a part of the operation's result. (unknown when: never) [surfaces: go, py, js, ts, tsx, rs, java, kt, cs, rb, php, swift, cpp]
- `wide_tolerance(Test, Check)` — Approximate numeric check uses a tolerance wide enough to admit zero or an input argument. (unknown when: tolerance or subject value cannot be evaluated) [surfaces: go, py, js, ts, tsx, java, kt, cs, rb, php, swift, cpp]
- `wildcard(Value)` — Value is a wildcard or any-argument matcher in an interaction assertion. (unknown when: a call that is not resolved gives the value) [surfaces: py, js, ts, tsx, java, kt, rb, php]

## Witnesses and allowed subjects

- `case_matrix(Case, CasePair, Family)`
- `effect_trace(Operation, Effect)`
- `feasible_path(Path)`
- `observation_trace(ConstraintObservation)`
- `paired_slice(Value, Operation, Check)`
- `revision_pair(Loss, CasePair, Change, Check, Value)`
- `source_span(Check, Value, Operation)`
- `typed_value(Loop, Value, Check)`
