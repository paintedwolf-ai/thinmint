# Query Evaluation

`internal/query` evaluates compiled plans against one declaration at a time (`Plan.Eval`, `Plan.EvalRule`, and `Plan.TraceRule`) under Kleene three-valued logic (`true`, `false`, `unknown`).

## Author-Order Evaluation

Clauses in `all` and `any` are evaluated in exact author-written order across matching, proof replay (`Plan.Eval`, `Plan.EvalRule`), and why-not tracing (`Plan.TraceRule`):

- `all` short-circuits on `false`; `any` short-circuits on `true`.
- Proof replay and `TraceRule` always see the same winning branch, proof step order, and decisive failing/unknown cause.

## Per-Declaration Predicate Memoization

During a single `Plan.Eval`, `Plan.EvalRule`, or `Plan.TraceRule` invocation (one declaration):

- **Predicate memo (`cache`)**: Maps `(predicateBody, boundArgs)` to `(Truth, visitCost)` for up to 512 distinct calls per declaration. On a hit, the evaluator charges the stored `visitCost` against `e.budget` so memoization never bypasses the visit budget.
- **Completeness**: a completeness condition depends only on its scope and the `Test` it names. The walk over that test's unknowns runs once per pair within a declaration, on its own bounded budget, and each use charges the rule one visit. A rule's cost therefore does not depend on which rule asked first. A walk that exhausts its budget exhausts the rule and is reported. Tracing repeats the walk so the proof names the blocking unknown.
- **Caching genuine unknowns**: A completed predicate call that evaluates to `unknown` while `e.budget >= 0` is cached just like `true` or `false`, avoiding redundant re-evaluation of the same unresolved predicate on the same bound arguments within the declaration.
- **Never caching budget exhaustion**: When `e.budget < 0`, the result is never stored in `cache`. A budget-exhausted evaluation stopped early due to the caller's remaining budget rather than a semantic property of the predicate and its arguments; caching it would misclassify a budget-starved call as a genuine `unknown` for subsequent callers with remaining budget and would record only the partial visit cost before exhaustion.
- **Lifetime**: `Eval`, `EvalRule`, and `TraceRule` release the memo table via `evaluation.release()`, clearing all node references and returning the map to `memoPool`. Memoization never crosses declarations.

## Bounds

Evaluation enforces three explicit, distinct bounds per rule and declaration, reported consistently across `Plan.Eval` / `Plan.EvalRule` (`Result.Bounded` + `Result.Diagnostics`) and `Plan.TraceRule` (`TraceResult.BudgetExhausted`, `TraceBinding.BudgetExhausted`, `TraceBinding.ProofTruncated`):

1. **Visit budget (`maxVisits = 10000`)**: Every selector and quantifier step decrements the budget. When exhausted during matching, `Result.Bounded` is set to `true`, `Result.Unknown` is incremented, and `<rule>: tuple budget exhausted` is recorded. When exhausted during proof replay, `Result.Bounded` is set to `true`, `Result.Unknown` is incremented, `<rule>: proof replay budget exhausted` is recorded, and `TraceRule` sets `BudgetExhausted = true` and `Truth = unknown`.
2. **Match cap (`32` witnesses per rule per declaration)**: Additional matches set `Result.Bounded` to `true` and emit `<rule>: N additional witnesses omitted`.
3. **Proof display cap (`maxSteps = 256` steps per witness)**: Truncated proof replays set `Result.Bounded` to `true` and emit `<rule>: proof display limit reached` (`TraceBinding.ProofTruncated = true`), kept distinct from visit-budget exhaustion.

A work or size limit can stop thinmint before it reaches the remaining checks
or subtests in a declaration. Review those checks and subtests manually.
Text and Markdown show the affected test count and the first location for
each limit. JSON counts each affected test in `run.truncated`. JSON and SARIF
warn once at a location shared by several rows of the same test. A gate can
still pass when analysis stops early. An unresolved call or a merge of
possible paths alone does not mean thinmint stopped reading the test.
