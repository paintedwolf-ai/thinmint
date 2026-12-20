# Query Evaluation

`internal/query` evaluates compiled plans against one declaration at a time (`Plan.Eval` and `Plan.TraceRule`) under Kleene three-valued logic (`true`, `false`, `unknown`).

## Author-Order Evaluation

Clauses in `all` and `any` are evaluated in exact author-written order across matching, proof replay (`Plan.Eval`), and why-not tracing (`Plan.TraceRule`):

- `all` short-circuits on `false`; `any` short-circuits on `true`.
- Proof replay and `TraceRule` always see the same winning branch, proof step order, and decisive failing/unknown cause.

Static AST-cost clause reordering (`orderClauses`) was evaluated on the pinned reading set and rejected: reordering caused +15 additional tuple-budget truncations (`numpy/numpy` +11, `fastify/fast-uri` +2, `colinhacks/zod` +2), broke byte-for-byte report parity, and was slower at 6 workers (+3.9%).

## Per-Declaration Predicate Memoization

During a single `Plan.Eval` or `Plan.TraceRule` invocation (one declaration):

- **Predicate memo (`cache`)**: Maps `(predicateBody, boundArgs)` to `(Truth, visitCost)` for up to 4,096 distinct calls per declaration, including genuine `unknown` results (never caching budget-exhaustion `unknown`).
- Both `Eval` and `TraceRule` release the memo table via `evaluation.release()`, clearing all node references and returning the map to `memoPool`. Memoization never crosses declarations.

A separate fully-bound fact lookup cache (`factCache`) was evaluated on the pinned reading set and rejected: hashing a bound fact key per call was slower than direct host fact lookups (+4.3% at 1 worker, +10.2% at 6 workers) and increased peak RSS (+21–34 MB) without narrowing partially-bound joins.

## Bounds

Evaluation enforces three explicit, distinct bounds per rule and declaration, reported consistently across `Plan.Eval` (`Result.Bounded` + `Result.Diagnostics`) and `Plan.TraceRule` (`TraceResult.BudgetExhausted`, `TraceBinding.BudgetExhausted`, `TraceBinding.ProofTruncated`):

1. **Visit budget (`maxVisits = 10000`)**: Every selector and quantifier step decrements the budget. When exhausted during matching, `Result.Bounded` is set to `true`, `Result.Unknown` is incremented, and `<rule>: tuple budget exhausted` is recorded. When exhausted during proof replay, `Result.Bounded` is set to `true`, `Result.Unknown` is incremented, `<rule>: proof replay budget exhausted` is recorded, and `TraceRule` sets `BudgetExhausted = true` and `Truth = unknown`.
2. **Match cap (`32` witnesses per rule per declaration)**: Additional matches set `Result.Bounded = true` and emit `<rule>: N additional witnesses omitted`.
3. **Proof display cap (`maxSteps = 256` steps per witness)**: Truncated proof replays set `Result.Bounded = true` and emit `<rule>: proof display limit reached` (`TraceBinding.ProofTruncated = true`), kept distinct from visit-budget exhaustion.
