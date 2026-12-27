# Circular membership examples

A lookup can agree with every input in a registry and still omit required cases. Suppose a test iterates over registered keys and checks that each is enabled. Removing a key also removes its test case.

If the implementation looks up the key in that same registry, T660 shows the loop, collection declaration and production lookup. Its [predicate](../predicates/circular.yaml) requires the same declaration on both sides of `iterated_membership(operation, loop)`, an unchanged loop element as the argument, and a positive check of the result. All modeled checks must satisfy this relationship in the same loop. A separate negative example defeats that rule. A conditional lookup may be one of several acceptance routes. The observation concerns the choice of inputs and does not prove that the lookup always succeeds.

T661 handles direct checks that each item belongs to the literal collection it came from. It compares binding identities. A second literal with identical members has an independent identity. Effectful operations, unresolved statements and unsupported iteration modes limit detection. Neither observation establishes that the test can be deleted.

| Adapter | Resolved source and predicate for T660 |
| --- | --- |
| Go | Package map literal, key range, comma-ok bit returned directly or guarding a true return. A unary key normalization and early false guards can precede the lookup. |
| Python | Top-level literal collection, direct iteration and returned membership comparison. Named imports from tracked siblings are supported. |

T660 admits a truth check or equality to literal true. A web `toBe(true)` uses SameValue and falls outside that predicate. Even with a truth check, the name `includes` alone cannot establish which method runs. Rust array `contains` also lacks a resolved membership check for T660 and T661.

Direct membership requires a modeled collection and item iteration. Go slice indices do not qualify. Named collection resolution excludes dynamic loading, nested module re-exports and aliases through mutable assignments. Declared identity is a source property. Runtime changes to module state or custom lookup behavior can change the outcome.
