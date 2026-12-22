# What a test checks about each call

Checking that a search returns two hits fixes the count but leaves their identities open. Checking the first hit's identifier adds evidence about part of that same result. Running the search again creates a separate result.

## Compose a query

A test selector can iterate `test.constraints`. The same links are available on each `operation.observations`. A `ConstraintObservation` has an operation, an optional result binding, an optional check and an optional comparison operand named `expected`. These fields refer to existing graph nodes. Use [test.observations](observations.md) for replay grouped by the exact checked value, including expressions without a producing call.

To ask whether size is the only constraint, first establish that all uses of the operation are known. Then require every observation to check cardinality directly. The [shared predicates](../predicates/constraints.yaml) and [shape rules](../rules/shape.yaml) illustrate this distinction.

- `establishes` classifies the link as execution, presence, type, cardinality, membership, projection, equality, relationship or effect. `check_kind` describes the comparison itself. A type check on a field has check kind type and link kind projection.
- `direct_observation` distinguishes direct checks and size operations from derived uses such as projections. A resolved identity transfer preserves directness. A comparison on the expected side alone cannot establish independent checking of that result.
- `independent_expectation` recognizes literals, supported literal collections, explicit type tokens and intrinsic unary checks. A dependency on the result gives false. Other calls and opaque operands generally give unknown. Independence concerns the expected operand only.
- `observations_complete` requires a closed set of modeled uses. A fresh binding can have a closed local scope after opaque setup. This cannot establish that setup succeeds. Conditional paths, ambiguous writes, possible opaque consumers and exhausted traversal budgets limit conclusions. The traversal budget is 65,536 steps per test. A possible write through a Go address has uncertain links, which cannot prove `establishes`. Discarded calls can also appear as uncertain execution evidence.
- `error_result` identifies a declared Go error slot. It does not infer an error contract from names.

See [adapter boundaries](observation-adapters.md) for type, presence and projection support.

## Review rules

[T700 and T701](../rules/shape.yaml) look for distinct inputs to one production definition checked only for type or presence, and for a result and its fields checked only by type. Both are low-priority leads. Positive and negative cases can legitimately verify availability. T700 excludes declared error results and requires a known input difference. A value check on the same output defeats the type-only claim.

The same rules distinguish a test that checks only execution (T702) from a result checked only for presence, type or size (T703). Either can be deliberate when the contract is limited to availability or shape.

T703 prints a replacement value only when every use of the result that could reject it has been evaluated. Lowering records the names it read in syntax it did not model, in branch conditions, in storage shared with a helper and in other subtests. When one of them may hold the result, through an assignment, an element or a captured variable, the finding is withheld. Replay also stops at an operation on the result that could fail, such as an index. The run warns with `T703 withheld:`, the name and its line. A harmless use such as logging can cause this too.

Numeric types follow the language. A Python or PHP integer does not satisfy a float check, a Python boolean satisfies an integer check, and JavaScript has a single number type.

With `--changed REV`, [T654](../rules/lost.yaml) queries `change.losses`. Each loss connects a prior equality to the list of revised observations. For example, replacing equality to `"ab"` with a requirement of two characters admits `"xb"`. thinmint verifies the original and a distinct candidate against **every** revised check. The old equality must reject the candidate. The JSON witness carries the candidate.

This comparison requires a matched declaration, one direct call with matching supported inputs, complete paths, no modeled writes and a single prior equality. It handles ASCII text and bounded nonempty homogeneous scalar sequences. Reference equality on a sequence cannot prove content equality. Unsupported comparisons, competing producers and unchanged exact constraints suppress the finding. Existing scalar replay takes precedence where it already has a witness.
