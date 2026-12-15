# Accepted values and vacuous checks

These observations use ordinary [shared predicates](../predicates/domains.yaml).
They do not depend on a test name, assertion count or coverage estimate.

## Equivalent case contracts

For a resolved deterministic scalar operation with identical literal arguments,
`family.equivalent` asks whether each case's accepted results are a subset of
the other's. For example, one test checks `f(3) == 4` and a second checks
`4 <= x` and `x <= 4` on the result of `f(3)`. Changing the upper bound to
five permits a new answer and defeats equivalence. A single shared answer
would not establish either direction.

T642 compares resolved calls to the same definition with identical inputs. Setup must
reduce to one isolated, resolved call. Unknown effects, multiple result
subjects and unsupported constraints preclude the claim. The modeled numeric
domain consists of signed 64-bit integers partitioned at predicate boundaries.
It says nothing about fractional outputs or language-specific coercions.
Boolean comparisons use both possible values. Text comparisons require
supported structural implications or an exact result. Exhausting the candidate
budget yields no proof.

## One comparison accounts for all checks

T634 requires a comparison on a result that implies every other check, with
at least one other check to explain. The implication must hold on the same
binding in the same state. For example, `x > 2` implies both `x >= 2` and
`x > 0`. An independent upper bound defeats that proof. Multiple candidate
values must still satisfy the full set. A result pinned to one value does
not qualify. Pairwise implications may appear as evidence in the same
review group.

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

## Comparing sibling cases

The [collective predicates](../predicates/collective.yaml) expose two
additional distinctions.

- T645 requires identical stimuli and strict inclusion. If one case requires
  `f(3) == 4` and another requires `f(3) > 0`, the latter accepts 1 while
  the former does not. thinmint verifies that every modeled answer admitted
  by the stricter check passes the weaker check and shows the distinguishing
  answer on the weaker case. Incomparable and equivalent domains do not qualify.
- T646 pairs static rows from the same declaration. Every changed argument
  must come directly from the corresponding parameter column. The checks
  must admit the same modeled domain and both displayed answers. This can
  be intentional for invariant properties. Changing only the display name
  or setting an exact expected result supplies no such witness.

Within a file, resolved scalar calls are grouped by production definition
so imported aliases can be compared. Other buckets retain the producer shape.
An unrestricted full scan adds a pass over cross-file pairs of isolated
production calls with the same language, definition and literal arguments.
It retains only eligible case graphs in addition to file-local work. Pair
and proof budgets still apply. File-local pairs are excluded in this pass.
Path selections and revision comparisons keep family evaluation file-local.

Go keyed subtests, pytest rows, and JS, TS and TSX `each` rows support the
parameter comparison. Rust macro-generated rows are not expanded. Rust
declarations can still be compared by accepted result domain. Raw runtime
state, callbacks, unknown argument values and dynamic dispatch can prevent
a comparison. No result proves that deleting a case is safe.
