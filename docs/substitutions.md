# Static replacements

A replacement is a candidate answer replayed against modeled checks. thinmint never edits or runs a target. A witness describes what the checks permit. A real implementation may be unable to produce the candidate. Unsupported projections, incompatible paths and exhausted budgets can leave the question unanswered.

A text check that expects a fragment of the input may accept returning the input unchanged. A check requiring a new suffix can rule out that answer.

| Fact | Strategies | Question |
| --- | --- | --- |
| `accepts(test, value, …)` | constant, argument, success, empty | Does one scalar candidate satisfy the joint requirements? |
| `consistent(test, value, literal)` | the given literal | Does the literal pass every check that depends on the value? |

Success means Boolean true. Empty includes zero, false, empty text or a supported empty collection.

A change rule can compare the earlier and later versions of a declaration through `change.pairs`. Select the pair for evidence and use `before` and `after` to inspect the two tests.

## Text

[T307](../rules/constraints.yaml) tries each literal argument against every check on the result, including membership, prefix and suffix checks. The boundary checks include Go’s `strings.HasPrefix` and `strings.HasSuffix` and Python’s `str.startswith` and `str.endswith` with one argument. An exact comparison or a fragment missing from the argument rules out the replacement. Text candidates are limited to 4096 bytes.
