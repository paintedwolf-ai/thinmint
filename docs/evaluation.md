# Query Evaluation

`internal/query` evaluates compiled plans against one declaration at a time (`Plan.Eval`) under Kleene three-valued logic (`true`, `false`, `unknown`).

## Clause Ordering

After verifying the predicate dependency DAG, `Compile` orders commutative `all` and `any` clauses in ascending estimated cost (`orderClauses` in `internal/query/compile.go`):

- Primitive fact checks have cost `1` (`4` for replay facts such as `accepts_*` and `tolerates_*`).
- Predicate calls inherit their memoized body cost plus `1`.
- Quantifiers (`exists`, `none`, `every`, `count`) have cost `10 * (1 + body cost)`.

Because `all` short-circuits on `false` and `any` short-circuits on `true`, placing cheap local facts ahead of quantifiers and multi-way joins avoids unnecessary traversal without altering three-valued semantics.

## Per-Declaration Indexing and Memoization

During a single `Plan.Eval` invocation (one declaration):

- **Fact index (`factCache`)**: Maps `(factName, boundArgs)` to `Truth` for up to 8,192 distinct calls per declaration.
- **Predicate memo (`cache`)**: Maps `(predicateBody, boundArgs)` to `(Truth, visitCost)` for up to 4,096 distinct calls per declaration, including genuine `unknown` results (never caching budget-exhaustion `unknown`).

Both tables are cleared and returned to a `sync.Pool` at the end of `Plan.Eval`, so memoization never crosses declarations and holds no references to scanned graphs after evaluation.

## Bounds

Evaluation enforces three explicit bounds per rule and declaration:

1. **Visit budget (`maxVisits = 10000`)**: Every selector and quantifier step decrements the budget. When exhausted, `Result.Bounded` is set to `true`, `Result.Unknown` is incremented, and `<rule>: tuple budget exhausted` is recorded in `Result.Diagnostics`.
2. **Match cap (`32` witnesses per rule per declaration)**: Additional matches set `Result.Bounded = true` and emit `<rule>: N additional witnesses omitted`.
3. **Proof cap (`maxSteps = 256` steps per witness)**: Truncated proof replays set `Result.Bounded = true` and emit `<rule>: proof display limit reached`.
