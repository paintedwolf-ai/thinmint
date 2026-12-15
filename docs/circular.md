# Circular membership examples

A lookup can agree with every input in a registry and still omit required cases. For example, removing a registry entry also removes an iteration from this test.

```python
from catalog import entries, enabled

def test_entries():
    for key in entries:
        assert enabled(key)
```

If the resolved function returns `key in entries`, T660 shows the loop, collection declaration and production lookup. Its [predicate](../predicates/circular.yaml) requires the same declaration on both sides of `iterated_membership(operation, loop)`, an unchanged loop element as the argument, and a positive check of the result. All modeled checks must satisfy this relationship in the same loop. A separate negative example defeats that rule. A conditional lookup may be one of several acceptance routes. The observation concerns the choice of inputs and does not prove that the lookup always succeeds.

T661 handles direct checks such as `for key in items: assert key in items` over a literal collection. It compares binding identities. A second literal with identical members has an independent identity. Effectful operations, unresolved statements and unsupported iteration modes limit detection. Neither observation establishes that the test can be deleted.

| Adapter | Resolved source and predicate for T660 |
| --- | --- |
| Go | Package map literal, key range, comma-ok bit returned directly or guarding a true return. A unary key normalization and early false guards can precede the lookup. |
| Python | Top-level literal collection, direct iteration and returned membership comparison. Named imports from tracked siblings are supported. |
| JavaScript, TypeScript, TSX | Top-level array literal, for-of iteration and returned includes call. Direct named imports and export aliases are supported. |
| Rust | Same-file top-level constant or static array, direct iteration and contains call. |

Direct membership requires a modeled collection and item iteration. Go slice indices and JavaScript for-in keys do not qualify. Named collection resolution excludes dynamic loading, nested module re-exports and aliases through mutable assignments. Declared identity is a source property. Runtime changes to module state or custom lookup behavior can change the outcome.
