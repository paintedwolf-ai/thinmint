# What a test checks about each call

Checking that a search returns two hits fixes the count but leaves their identities open. Checking the first hit's identifier adds evidence about part of that same result. Running the search again creates a separate result.

## Compose a query

A test selector can iterate `test.constraints`. The same links are available on each `operation.observations`. A `ConstraintObservation` has an operation, an optional result binding, an optional check and an optional comparison operand named `expected`. These fields refer to existing graph nodes.

To ask whether size is the only constraint, first establish that all uses of the operation are known. Then require every observation to check cardinality directly. The [shared predicates](../predicates/constraints.yaml) and [shape rule](../rules/shape.yaml) illustrate this distinction.

- `establishes` classifies the link as execution, presence, type, cardinality, membership, projection, equality, relationship or effect. `check_kind` describes the comparison itself. A type check on a field has check kind type and link kind projection.
- `direct_observation` distinguishes direct checks and size operations from derived uses such as projections. A resolved identity transfer preserves directness. A comparison on the expected side alone cannot establish independent checking of that result.
- `constraint_kind` names the direct constraint or an independent shape constraint on a part. For example, `len(cart.items) == 2` constrains cardinality on a projection. A constructor pattern can establish presence while leaving the constraint unknown because an arbitrary non-null value need not have that constructor. Only witness validation proves that an alternative passes.
- `observations_complete` requires a closed set of modeled uses. A fresh binding can have a closed local scope after opaque setup. This cannot establish that setup succeeds. Conditional paths, ambiguous writes, possible opaque consumers and exhausted traversal budgets limit conclusions. The traversal budget is 65,536 steps per test. A possible write through a Go address has uncertain links, which cannot prove `establishes`. Discarded calls can also appear as uncertain execution evidence.
- `error_result` identifies a declared Go error slot. It does not infer an error contract from names.

See [adapter boundaries](observation-adapters.md) for type, presence and projection support.

## Review rules

[T703](../rules/shape.yaml) considers production results checked only for presence, type or size. For example, checking that a result is a dictionary and that its name entry is a string leaves the name open. Checking the actual name rules out this finding. These checks may be enough when the contract covers only availability or shape.

On the web, `expect(value).not.toBeNull()` checks presence relative to null. `toBeDefined()` excludes undefined and admits null. That distinction is unresolved for replay.

T703 needs evidence that the modeled checks and other uses admit different values. A known return must differ from the replacement. For an unresolved return the analyzer must demonstrate two distinct possibilities. A size check of zero on a string or list alone cannot show different contents.

A single replacement appears in an `observation_trace`. For an `observation_pair`, the JSON field `validated_value` encodes two entries with `type` and `value`. Both pass, so the recommendation leaves the choice of which to reject to the reviewer. If the element kind is unknown, the pair can show different lengths without claiming specific contents. Sequence examples use scalar kinds from the returned values. A declared sequence needs an explicitly variable-length result type. Named or unresolved types can conceal a fixed size.

A size check can admit the wrong elements even if another test calls the same function with identical arguments and checks the contents. The recommendation uses the expectations on this result alone. Checks on a result shared by a parent test and its subtests still constrain replay.

Checks can rule out candidates in different ways. For example, in Python a Boolean satisfies an `isinstance` check for `int`, but an integer fails one for `float`. An operation outside a check that receives the result, or may receive it, can also reject a value. An index is one example. The finding is then withheld, and the run warns with the rule and the line of that operation, as in `T703 withheld:`.

With `--changed REV`, [T654](../rules/lost.yaml) queries `change.losses`. Each loss connects a prior equality to the list of revised observations. For example, replacing equality to `"ab"` with a requirement of two characters admits `"xb"`. thinmint verifies the original and a distinct candidate against **every** revised check. The old equality must reject the candidate. The JSON witness carries the candidate.

This comparison requires a matched declaration, one direct call with matching supported inputs, complete paths, no modeled writes and a single prior equality. It handles ASCII text and bounded nonempty homogeneous scalar sequences. Reference equality on a sequence cannot prove content equality. Unsupported comparisons, competing producers and unchanged exact constraints suppress the finding. Existing scalar replay takes precedence where it already has a witness.

For text, a loss requires a size projection or a direct constraint on content, such as a substring or a presence check. For example, requiring that a string contain `ab` and exclude `!` permits `abx`. The analyzer must establish the meaning of the operation. A Rust method named `len` alone does not establish a size projection. An explicit framework table can supply one. A constructor pattern such as `Some(_)` cannot be satisfied by a bare string or sequence.
