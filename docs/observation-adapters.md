# Assertion operands

Adapters retain the subject of a check so a rule can ask what the assertion observes. For example, `assert isinstance(load(), Item)` and `expect(load()).toBeInstanceOf(Item)` both produce a `type` check. Operand zero is the result of `load()`. Operand one is the type target. A negative type check carries the `negated` variant. Neither form establishes the contents of the result.

| Adapter | Type evidence | Boundaries |
| --- | --- | --- |
| Go | Testify `IsType` and `IsTypef`, or `if _, ok := x.(T); !ok { t.Fatal() }` | Testify requires an imported package and bound test handle. A guard must test the same boolean directly or with `!`, discard the asserted value and have one failure statement with no alternative. |
| Python | `isinstance`, comparisons with `type(x)`, unittest `assertIsInstance` and `assertNotIsInstance` | Explicit local or module bindings of the builtin names disable those projections. Dynamic rebinding and wildcard imports can limit resolution. |
| JavaScript, TypeScript and TSX | `instanceof`, `toBeInstanceOf` and comparisons of `typeof x` with a string literal | TypeScript annotations and casts provide no runtime assertion. A settled promise payload remains a distinct projection. |
| Rust | `<dyn std::any::Any>::is::<T>(x)` and comparisons of `std::any::Any::type_id(x)` with `std::any::TypeId::of::<T>()` | Only explicit paths have this interpretation. An arbitrary method named `is` or `type_id` has no inferred type role. |

Null exclusion produces `present`. The `defined` variant records exclusion of JavaScript `undefined`. Rust option and result predicates retain the selected variant, including when negated. These facts describe the assertion syntax and assume standard framework behavior.

Membership uses collection first and item second for both `contains` and `excludes`. Explicit length matchers produce `length` or `not_length`. Comparisons on a size projection retain the comparison operator and a link to the measured input through `SizeOf`. JavaScript strict comparisons and `toBe` carry the `reference` variant so consumers can distinguish object identity from structural equality. Primitive operands still compare by value.

The analyzer parses source without invoking target code. User-defined operators, custom matchers and unresolved bindings limit what these facts establish.

## Field and element projections

`ProjectionBase` follows a member or an indexed element back to its receiver. In `items[position()].label`, the projected result belongs to `items`. The key operation remains a separate dependency. Slice expressions and method results have no inferred base through this API.

JavaScript, TypeScript and TSX support flat object declarations such as `const {rows, heading: title} = load()`. Both properties share the same invocation. Nested patterns, default expressions, dynamic keys, rest properties and shadowed bindings leave the test incomplete.
