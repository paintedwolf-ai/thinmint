# Static replacements

A replacement is a candidate answer replayed against modeled checks. thinmint never edits or runs a target. A witness describes what the checks permit. A real implementation may be unable to produce the candidate. Unsupported projections, incompatible paths and exhausted budgets can leave the question unanswered.

Suppose two inputs should lead to different decisions. If both tests check only for success, returning true for every input can pass. An additional case requiring rejection defeats this particular substitution.

The [shared rules](../rules/substitutions.yaml) select a strategy for each fact. The compiler rejects incompatible choices.

| Fact | Strategies | Question |
| --- | --- | --- |
| `accepts(test, value, …)` | constant, argument, success, empty | Does one scalar candidate satisfy the joint requirements? |
| `consistent(test, value, literal)` | the given literal | Does the literal pass every check that depends on the value? |
| `accepts_iteration(test, loop)` | fixed answer | Can the loop checks admit one answer across iterations? |
| `accepts_sequence(test, value)` | repetition | Can a [sequence](sequence.md) contain copies of a single element? |
| `accepts_family(group, …)` | constant, argument, success, empty | Does one strategy work for every modeled invocation of the resolved function? |
| `accepts_effect(test, op, …)` | omit_write | Does the checked return survive omission of a summarized write? |

Success means Boolean true. Empty includes zero, false, empty text or a supported empty collection. Argument uses one fixed argument position across a family.

Use `family.pairs` for pairwise comparisons. Select from `families` to emit once per file-local operation group. Use `tables` for rows expanded from one declaration. The analyzer skips a table or family with more than 91 cases and reports the limit. A claim about one table excludes other declarations and runtime-generated cases.

T648 tries argument substitution across a family. Two cases of `scale(n, k)` with `k` equal to one accept a function that returns `n`.

## Text

[T307](../rules/constraints.yaml) tries each literal argument against every check on the result, including membership, prefix and suffix checks. The boundary checks include Go’s `strings.HasPrefix` and `strings.HasSuffix` and Python’s `str.startswith` and `str.endswith` with one argument. An exact comparison or a fragment missing from the argument rules out the replacement. Text candidates are limited to 4096 bytes.

## One answer across iterations

[T309](../rules/families.yaml) selects `test.loops` using `accepts_iteration(test, loop)`. The call must take an argument derived from the loop element. The rule asks whether the modeled checks accept one answer even if the arguments differ. It cannot establish that the loop actually runs or receives distinct inputs.

If every category must be either red or blue, always returning red passes. Checking the expected category for each item can rule that out. A fixed collection obtained before the loop yields a symbolic member under a stable, nonempty collection assumption. Exact size-one checks yield a common shape without assuming an element type. An unrelated projection or unsupported use can prevent a proof.

The default replay scope is `loop`. With a resolved production definition, direct equality checks that require different literal results are cited as counterevidence. A `resolved-calls` claim requires another declaration and the same accepted answer for every modeled direct call to that definition in the selected tests. Unsupported combinations, incomplete tests and more than 256 calls prevent this broader claim. Skipped tests and indirect calls are outside it. Equal names alone never link declarations.

Membership and cardinality can be intentional invariants. Review whether the mapping itself needs protection before changing a test.
