# How Thin analyzes a checkout

## Pipeline

1. The repository reader asks Git for tracked entries. Revision comparisons use raw commit blobs, without checkout, smudge filters or project build commands. A tracked content search uses index membership. Thin does not read the referenced file to prove that its text occurs.
2. [Adapters](../internal/graph) lower Tree-sitter nodes into declarations, checks, operations, control flow and value dependencies. Parser trees are freed after each file. A shared definition index lets workers lower one test file at a time. A declaration can expand into multiple static cases.
3. [The compiler](../internal/query) reads YAML and JSON modules into one typed plan. It resolves named predicate calls and validates selectors against the [registry](../internal/engine/registry.go). The generic evaluator uses three truth values and bounded quantification.
4. [The analysis engine](../internal/engine) supplies facts about the test graph, families of similar cases and revision pairs. A positive proof can provide source spans, a feasible path, an implication or a replayed alternative result. Reports group evidence by declaration. Order is independent of worker scheduling.
5. [The evaluation tool](evaluation.md) samples findings, unresolved cases and quiet tests separately. Source hashes and lineages help prevent label reuse and evaluation leakage.

## Supported surfaces

| Source | Recognized examples | Important limits |
| --- | --- | --- |
| Go | `_test.go`, testing functions, subtests, keyed table rows, failure branches, selected assert and require calls | No general package loader, interface dispatch or build-tag evaluation |
| Python | Test functions, pytest cases, assertions, selected unittest checks and mock calls | No fixture execution, dynamic attributes or general import machinery |
| JavaScript | Test callbacks, expect chains, selected assert methods and static rows | Dynamic registration, aliases and asynchronous failure behavior can be unresolved |
| TypeScript | The same test forms with a separate TypeScript grammar | No type checker, project resolution or transpilation |
| TSX | The same checks in files parsed with the TSX grammar | No component rendering or DOM execution |
| Rust | Test attributes, assertion macros and selected variants | No macro expansion, crate build or trait solving |

See [file discovery](../internal/graph/parser.go), [declarations](../internal/graph/discover.go), [framework operands](../internal/graph/assert.go) and the [paired fixtures](../rules_test.go). Framework recognition is structural. A user-defined API with a familiar call shape can be ambiguous. The six surfaces share the rule catalog. The facts available for individual constructs vary.

## Interpreting evidence

- **Value flow.** Aliases can share an identity. Separate calls have distinct results. Helper summaries follow available definitions and selected local imports. Dynamic dispatch, recursion, escaped state, callbacks and incomplete code can interrupt the analysis.
- **Paths.** A modeled path can include a zero-iteration visit, a conditional return or a caught failure. Static feasibility is relative to the graph. A production invariant unknown to Thin may exclude that path at runtime.
- **Alternative results.** Thin replays typed candidates on the supported checks, including simple integer bounds, membership, equality and length. It declines unsupported combinations, including ambiguous mixed subjects. Finding an accepted result demonstrates a limitation of the checks. Failure to construct one does not prove the checks sufficient.
- **Families.** Comparisons are file-local and grouped by producer shape. A repeated expression can be intentional when setup differs. A common response must satisfy all represented cases. Large families and pair enumerations are bounded. Inspect the member spans and the omitted count.
- **Changes.** A claim about lost protection requires comparable base evidence. A source change can affect helper callers and tracked-read membership. Unresolved imports and ambiguous renames can hide impacts. A paired before/after comparison is local to the modeled checks.
- **Partial scans.** An unresolved declaration may still support an assertion-local finding. A warning, an unknown fact, a limit or a missing declaration is a reason to inspect the source. Do not infer a clean bill of health from an empty report.

## Extending the analyzer

First express the relationship in the [predicate library](../predicates) using existing facts. Add a primitive only when the graph exposes a relation the query language cannot express. Keep its type signature and implementation together in the engine. Extend adapters for missing facts and verify both polarities across the affected languages. Severity, advice and the decision to emit belong in [rules](../rules). Never dispatch by rule ID in an adapter or the evaluator.
