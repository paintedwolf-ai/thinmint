# Query evaluation

The [evaluator](../internal/query/eval.go) runs a rule on one test or change
at a time. It evaluates conditions in the order written. In an `all`, the
first false condition decides the result. In an `any`, the first true one
does. An unknown condition leaves room for a later decisive answer.

## Matching and proof

`Plan.Eval` runs the rules for a scope. `Plan.EvalRule` runs one rule.
Each rule has 10,000 visits to find matches across its candidate bindings.
The evaluator replays the first 32 distinct matches to produce evidence,
with a fresh visit budget for each replay.

Read the [result](../internal/query/query.go) in three parts.

- `Matches` contains the matches confirmed by replay. Proofs show at most
  256 steps. Shortening the proof preserves the match.
- `Unknown` counts undecided evaluations. `Open` names their causes.
  If matching runs out of visits, the rule records an unknown. For
  `about: checks`, the evaluator omits the tuple budget warning when the
  completeness guard already rules out confirming any match.
- `Cuts` distinguishes exhausted budgets, failed replays, omitted matches
  and shortened proofs. A replay that cannot confirm a match leaves it
  unknown. See [CI behavior](ci.md#pipeline-contract) for which limits
  can leave a gate incomplete.

## Tracing and reuse

`Plan.TraceRule` traces up to 64 candidate bindings, including ones that
failed or stayed unknown. `BindingsTruncated` means some bindings are
missing from the trace. `ProofTruncated` means a binding has shortened
evidence. `BudgetExhausted` records a visit limit.

During matching, the evaluator caches up to 512 predicate calls by body
and bound arguments. A hit charges the original visit cost. The cache can
hold a completed unknown answer but never a budget exhaustion. Each
invocation releases its cached answers before returning.

A completeness check costs one visit. Its walk over the test’s unknowns
has a separate budget. Exhausting that budget exhausts the rule. Matching
reuses completed walks by scope and test. Proof replay and tracing repeat
the work to show which condition mattered.
