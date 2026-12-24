# Assertion operands

Adapters retain the subject of a check so a rule can ask what the assertion observes. For example, Python `assert isinstance(load(), Item)` and Go `assert.IsType(t, Item{}, load())` both produce a `type` check. Operand zero is the result of `load()`. Operand one is the type target. A negative type check carries the `negated` variant. Neither form establishes the contents of the result.

| Surface | Type evidence | Boundaries |
| --- | --- | --- |
| Go | Testify `IsType` and `IsTypef`, or `if _, ok := x.(T); !ok { t.Fatal() }` | Testify requires an imported package and bound test handle. A guard must test the same boolean directly or with `!`, discard the asserted value and have one failure statement with no alternative. |
| Python | `isinstance`, comparisons with `type(x)`, unittest `assertIsInstance` and `assertNotIsInstance` | Explicit local or module bindings of the builtin names disable those projections. Dynamic rebinding and wildcard imports can limit resolution. |

Null exclusion produces `present`. These facts describe the assertion syntax and assume standard framework behavior.

Membership uses collection first and item second for both `contains` and `excludes`. Explicit length matchers produce `length` or `not_length`. Comparisons on a size projection retain the comparison operator and a link to the measured input through `SizeOf`.

The analyzer parses source without invoking target code. User-defined operators, custom matchers and unresolved bindings limit what these facts establish.

## Field and element projections

`ProjectionBase` follows a member or an indexed element back to its receiver. In `items[position()].label`, the projected result belongs to `items`. The key operation remains a separate dependency. Slice expressions and method results have no inferred base through this API.
