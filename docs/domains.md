# Vacuous checks

This observation uses ordinary [shared predicates](../predicates/domains.yaml).
It does not depend on a test name, assertion count or coverage estimate.

## Universal conditions

[T625](../rules/bypass.yaml) asks whether every modeled check would accept an empty input without
running the element predicate. An assertion that a result contains the
expected items defeats this whole-test claim. A fixed nonempty literal or
a supported helper returning one rules out the empty case. A dynamic
iterable is conditional evidence only. The analyzer does not establish
that production can actually return an empty collection.

| Adapter | Supported shapes |
| --- | --- |
| Go | Rejection of `slices.ContainsFunc` with a function literal |
| Python | `all` or negated `any` over a single unfiltered generator or list comprehension |

The Go adapter checks the callback for possible test actions. An unresolved
callback or one that may perform its own check can leave the result unknown.
The Python form requires the builtin quantifier. A local binding with the
same name does not establish that identity. An unrelated assertion can also
prevent this whole-test claim.
