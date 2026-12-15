# Static replacements

A replacement is a candidate answer replayed against modeled checks. thinmint never edits or runs a target. A witness describes what the checks permit. A real implementation may be unable to produce the candidate. Unsupported projections, incompatible paths and exhausted budgets can leave the question unanswered.

Suppose two inputs should lead to different decisions. If both tests check only for success, returning true for every input can pass. An additional case requiring rejection defeats this particular substitution.

This selector comes from [the shared rules](../rules/substitutions.yaml).

```yaml
scope: family
select:
  from: families
  as: group
  where:
    all:
    - call: [family.varied, group]
    - fact: [accepts_family, group, success]
```

The same selector can be written in JSON. Facts with more than one substitution take a typed strategy. The compiler rejects a strategy that belongs to another fact.

| Fact | Strategies | Question |
| --- | --- | --- |
| `accepts(test, value, …)` | constant, argument, success, empty | Does one scalar candidate satisfy the joint requirements? |
| `accepts_observation(group, …)` | constant, argument, success, empty, membership, zero_size, identity, duplicate, reversed | Which [alternatives](counterexamples.md) pass the checks on [one output](observations.md)? |
| `accepts_iteration(test, loop)` | fixed answer | Can the loop checks admit one answer across iterations? |
| `accepts_sequence(test, value)` | repetition | Can a [sequence](sequence.md) contain copies of a single element? |
| `accepts_pair(pair, …)` | constant, swapped | Can two cases share an answer or exchange answers? |
| `accepts_family(group, …)` | constant, argument, success, empty | Does one strategy work for every modeled invocation of the resolved function? |
| `accepts_effect(test, op, …)` | omit_write | Does the checked return survive omission of a summarized write? |
| `accepts_comparison(test, check, …)` | both_missing | Does equality hold when two standard nullable lookups both miss? |

Success means Boolean true. Empty includes zero, false, empty text or a supported empty collection. Argument uses one fixed argument position across a family. Nullable lookups assume standard DOM methods or Python mapping behavior. Custom methods may have stronger contracts. Error projections model the displayed representation and cannot establish the runtime type of a failure.

Use `family.pairs` for pairwise comparisons. Select from `families` to emit once per file-local operation group, even when many pairs qualify. The additional cross-file pass supplies pairs only. Use `tables` for rows expanded from one declaration. Groups above 91 cases are truncated with a diagnostic. A claim about one table excludes other declarations and runtime-generated cases.

[Domain comparisons](domains.md) distinguish a strictly weaker check from interchangeable outputs (T645–T646). T647–T648 try success and argument strategies. T649 follows [summary inputs](summaries.md) to find a parameter that cannot affect a checked output. T650 examines missing lookups.

## One answer across iterations

T309 selects `test.loops` using `accepts_iteration(test, loop)`. The call must take an argument derived from the loop element. The rule asks whether the modeled checks accept one answer even if the arguments differ. It cannot establish that the loop actually runs or receives distinct inputs.

```python
def test_categories():
    for item in items():
        assert classify(item) in ["red", "blue"]
```

Here "red" passes on every iteration. Checking the expected category for each item defeats that example. A fixed collection obtained before the loop yields a symbolic member under a stable, nonempty collection assumption. Exact size-one checks yield a common shape without assuming an element type. An unrelated projection or unsupported use can prevent a proof.

The default replay scope is `loop`. With a resolved production definition, direct equality checks that require different literal results are cited as counterevidence. A `resolved-calls` claim requires another declaration and the same accepted answer for every modeled direct call to that definition in the selected tests. Unsupported combinations, incomplete tests and more than 256 calls prevent this broader claim. Skipped tests and indirect calls are outside it. For Go package selectors use `--compiler`. Equal names alone never link declarations.

Membership and cardinality can be intentional invariants. Review whether the mapping itself needs protection before changing a test.
