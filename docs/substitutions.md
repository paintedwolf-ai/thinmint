# Static replacements

A replacement is a candidate answer replayed against modeled checks. Thin never edits or runs a target. A witness describes what the checks permit. A real implementation may be unable to produce the candidate. Unsupported projections, incompatible paths and exhausted budgets can leave the question unanswered.

For instance, suppose one row requires an error containing "missing" and another requires "invalid". A single error with the message "missing invalid" could pass both. Requiring mutually exclusive codes or distinct exact messages defeats this particular substitution. The common text may still be appropriate if the public contract only promises diagnostic text.

This is the selector for that observation in [the shared rules](../rules/substitutions.yaml).

```yaml
scope: table
select:
  from: tables
  as: group
  where:
    fact: [accepts_messages, group, preserve_message]
```

The same selector can be written in JSON. Each fact takes a typed strategy. The compiler rejects a strategy that belongs to another fact.

| Fact | Strategies | Question |
| --- | --- | --- |
| `accepts(test, value, …)` | constant, argument, success, empty | Does one scalar candidate satisfy the joint requirements? |
| `accepts_result(test, value, …)` | constant, argument, success, empty | Can this result change while independent results stay fixed? |
| `accepts_observation(group, …)` | constant, argument, success, empty, membership, zero_size | Which alternatives pass the checks on [one output](observations.md)? |
| `accepts_text(test, value, …)` | identity, first_only, duplicate, reversed, empty | Which [text alternatives](counterexamples.md) survive direct checks? |
| `accepts_sequence(test, value, …)` | first_only, duplicate, reversed, empty, discard_previous | Can a [sequence](sequence.md) lose elements or change order? |
| `accepts_state(test, record, …)` | unchanged, discard_previous | Can an update leave a [record](state.md) unchanged or reset other fields? |
| `accepts_outcome(test, value, …)` | wrong_failure, unrelated | Does a [different outcome](failure.md) satisfy a status check? |
| `accepts_iteration(loop, empty)` | empty | Can empty output bypass the [final loop](counterexamples.md#final-loop)? |
| `accepts_pair(pair, …)` | constant, swapped | Can two cases share an answer or exchange answers? |
| `accepts_family(group, …)` | constant, argument, success, empty, [tied_arguments, fixed_branch, toggle_boundary](alternatives.md) | Does one strategy work for every modeled invocation of the resolved function? |
| `accepts_effect(test, op, …)` | omit_write | Does the checked return survive omission of a summarized write? |
| `accepts_error(test, value, …)` | preserve_message | Does another rejection satisfy presence and text checks? |
| `accepts_messages(group, …)` | preserve_message | Does one text satisfy differing fragment requirements at the same rejection site across the table? |
| `accepts_comparison(test, check, …)` | both_missing | Does equality hold when two standard nullable lookups both miss? |

Success means Boolean true. Empty includes zero, false, empty text or a supported empty collection. Argument uses one fixed argument position across a family. Nullable lookups assume standard DOM methods or Python mapping behavior. Custom methods may have stronger contracts. Error projections model the displayed representation and cannot establish the runtime type of a failure.

Use `family.pairs` for pairwise comparisons. Select from `families` to emit once per file-local operation group, even when many pairs qualify. The additional cross-file pass supplies pairs only. Use `tables` for rows expanded from one declaration. Groups above 91 cases are truncated with a diagnostic. A claim about one table excludes other declarations and runtime-generated cases.

[Domain comparisons](domains.md) distinguish a strictly weaker check from interchangeable outputs (T645–T646). T647–T648 try success and argument strategies. T649 follows [summary inputs](summaries.md) to find a parameter that cannot affect a checked output. T650 examines missing lookups. T205 and T206 examine single rejections and whole tables respectively.
