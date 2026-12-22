# Vacuous checks

This observation uses ordinary [shared predicates](../predicates/domains.yaml).
It does not depend on a test name, assertion count or coverage estimate.

## Universal conditions

T625 asks whether every modeled check would accept an empty input without
running the element predicate. An assertion that a result contains the
expected items defeats this whole-test claim. A fixed nonempty literal or
a supported helper returning one rules out the empty case. A dynamic
iterable is conditional evidence only. The analyzer does not establish
that production can actually return an empty collection.

| Adapter | Supported shapes |
| --- | --- |
| Go | Rejection of `slices.ContainsFunc` with a function literal |
| Python | `all` or negated `any` over a single unfiltered generator or list comprehension |
| JavaScript, TypeScript, TSX | Array `every` or rejected `some` with an inline function |
| Rust | `iter()` or `into_iter()` followed by `all` or rejected `any` with a closure |

The callback is opaque. Captures and effects inside it remain unknown.
Methods are recognized structurally and can be ambiguous on custom types.
Locally visible Python overrides and local Go package shadowing suppress
the assumption. Indirect callbacks, filtered comprehensions and general
collection mutations are outside these guarantees. Absence of the finding
can mean that an unrelated check prevented a whole-test claim.
