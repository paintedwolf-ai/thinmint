# Assertion operands

Adapters retain the subject of a check so a rule can ask what the assertion observes. In Python, `assert isinstance(load(), Item)` produces a `type` check. Operand zero is the result of `load()`. Operand one is the type target. A negative type check carries the `negated` variant. Neither form establishes the contents of the result.

A concrete alternative must also pass the type check. Replay uses a recognized runtime tag or the resolved identity of a supported built-in type. A project class named `List` may reject every ordinary list. An unresolved type operand leaves the observation in place and prevents a validated alternative.

Python’s `unittest` also provides `assertIsInstance` and `assertNotIsInstance`. A local binding that shadows `isinstance` can prevent recognition of the builtin. Go’s Testify `IsType` and `IsTypef` checks have unknown comparison semantics, so they cannot establish a [type-only finding](operation-observations.md#review-rules).

Null exclusion produces `present`. These facts describe the assertion syntax and assume standard framework behavior.

Membership uses collection first and item second for both `contains` and `excludes`. Explicit length matchers produce `length` or `not_length`. Comparisons on a size projection retain the comparison operator and a link to the measured input through `SizeOf`.

The analyzer parses source without invoking target code. User-defined operators, custom matchers and unresolved bindings limit what these facts establish.

## Field and element projections

`ProjectionBase` follows a member or an indexed element back to its receiver. In `items[position()].label`, the projected result belongs to `items`. The key operation remains a separate dependency. Slice expressions and method results have no inferred base through this API.
