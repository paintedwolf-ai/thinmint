# What a test checks about each call

Consider an assertion that checks the number of search hits.

```python
hits = search("wolf")
assert len(hits) == 2
```

The equality constrains the integer returned by `len`. The only constraint on the result of `search` is cardinality. Adding `assert hits[0].id == 7` contributes a projection of the same result. Repeating `search("wolf")` creates a different binding.

## Compose a query

A test selector can iterate `test.constraints`. The same links are available on each `operation.observations`. A `ConstraintObservation` has an operation, an optional result binding, an optional check and an optional comparison operand named `expected`. These fields refer to existing graph nodes. Use [test.observations](observations.md) for replay grouped by the exact checked value, including expressions without a producing call.

This example asks whether the only checks of a result constrain its size. It can be saved as a standalone rule file. An empty result can be exactly the intended contract, so this is an exploratory query.

```yaml
schema: thinmint.rules/v1
rules:
- id: E100
  title: Size alone
  scope: test
  severity: low
  observation: true
  select:
    from: test.constraints
    as: link
    where:
      all:
      - fact: [observations_complete, link.operation]
      - every:
          from: link.operation.observations
          as: item
          where:
            all:
            - fact: [establishes, item, cardinality]
            - call: [observation.direct, item]
  witness: observation_trace
  risk: The expected count may also describe a different set of results.
  advice: If identity matters, compare the returned identifiers.
```

The equivalent JSON condition is
`{"fact":["establishes","item","cardinality"]}`.
The [shared predicates](../predicates/constraints.yaml) compose these facts in either syntax.

- `establishes` classifies the link as execution, presence, type, cardinality, membership, projection, equality, relationship or effect. These categories have no inherent ordering. `check_kind` describes the comparison itself. A type check on a field has check kind type and link kind projection.
- `direct_observation` distinguishes direct checks and size operations from derived uses such as projections. A resolved identity transfer preserves directness. A comparison on the expected side alone cannot establish independent checking of that result.
- `independent_expectation` recognizes literals, supported literal collections, explicit type tokens and intrinsic unary checks. A dependency on the result gives false. Other calls and opaque operands generally give unknown. Independence concerns the expected operand only.
- `observations_complete` requires a closed set of modeled uses. A fresh binding can have a closed local scope after opaque setup. This cannot establish that setup succeeds. Conditional paths, ambiguous writes, possible opaque consumers and exhausted traversal budgets limit conclusions. The traversal budget is 65,536 steps per test. A possible write through a Go address has uncertain links, which cannot prove `establishes`. Discarded calls can also appear as uncertain execution evidence.
- `error_result` identifies a declared Go error slot. It does not infer an error contract from names.

See [adapter boundaries](observation-adapters.md) for type, presence and projection support.

## Review rules

[T700 and T701](../rules/shape.yaml) look for distinct inputs to one production definition checked only for type or presence, and for a result and its fields checked only by type. Both are low-priority leads. Positive and negative cases can legitimately verify availability. T700 excludes declared error results and requires a known input difference. A value check on the same output defeats the type-only claim.

With `--changed REV`, [T654](../rules/lost.yaml) queries `change.losses`. Each loss connects a prior equality to the list of revised observations. For example, replacing equality to `"ab"` with a requirement of two characters admits `"xb"`. thinmint verifies the original and a distinct candidate against **every** revised check. The old equality must reject the candidate. The JSON witness carries the candidate.

This comparison requires a matched declaration, one direct call with matching supported inputs, complete paths, no modeled writes and a single prior equality. It handles ASCII text and bounded nonempty homogeneous scalar sequences. Reference equality on a sequence cannot prove content equality. Unsupported comparisons, competing producers and unchanged exact constraints suppress the finding. Existing scalar replay takes precedence where it already has a witness.
