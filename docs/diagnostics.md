# Investigate incomplete analysis

Run `thinmint scan --format json` from the project root and inspect its top-level `diagnostics` [breakdown](../internal/engine/diagnostics.go).

Read `languages` first. Each language contains framework groups. For example, `languages.go.testing.reasons` counts the declarations affected by each limitation in that group. Select a common cause, then inspect the matching entries in `affected`. Each entry includes the declaration, check count and first known site of each cause, which can be in a helper file. Declaration-level limitations and query limits point to the declaration. Lines and columns are one-based.

- `tests` counts selected declarations including statically expanded rows. Use positional paths or `--changed REV` to narrow the population. The group limit leaves these counts intact.
- `unresolved_tests` counts declarations marked incomplete while lowering the graph. A test with unresolved calls can still have recognizable checks. Calls in expressions can produce unknown values without making a whole declaration incomplete.
- `checks` includes [compile-time checks](frontend.md#evaluated), counted once per source site within a declaration. Only runtime checks can be linked to operations.
- `unrecognized` counts non-skipped declarations with no recognized checks. These can be setup-only parents of subtests, unsupported assertion styles or genuinely unguarded tests.
- `reasons` counts recorded causes. Several can overlap, and a reason can recur at distinct sites in one declaration. Query truncation and unpaired revision comparisons appear even for complete graphs. Inspect `run.errors`, `run.unanalyzed_paths` and `run.gate_cuts` for coverage failures, and `run.warnings` for other rule budgets and file-level problems. A file with parse loss warns with the number of declarations that contain the loss or read a binding from a lossy statement. Selecting a module member checks the binding it reads and the module declarations. Damage confined to the body of an unrelated function does not by itself make the test unreadable. Damage inside a module-level initializer expression—including an arrow function or function expression assigned at module scope—remains conservative when reading the module namespace. Recovery can leave declarations after an unbalanced delimiter undiscovered, so the count can be zero.
- `run.truncated` counts recorded limits. One test can contribute several, including a shortened proof that preserves its answer. Text and Markdown show the affected test count and first location for each limit. If thinmint stopped reading a test, review the remaining checks and subtests manually.
- `run.unknowns` counts why rules could not decide. `unevaluated use of the observed result` means that a replacement value was found for T703 but another operation receives the result, or may receive it, and might reject the value. The matching warning names the line.

[T625](domains.md) asks whether every modeled check could pass on empty input. Inspect the iterable and any checks in the callback before concluding that the test needs a cardinality check.

[T626](../rules/origins.yaml) looks for two distinct calls inside a broad expected-failure check whose callees can fail in a compatible way. Two exits from one call do not qualify. An unresolved call can leave the result unknown. Inspect the arguments and branches to determine whether both failures are possible in this test. The analysis can identify a failure in a callee without proving that these arguments reach it.

[Framework labels](../internal/frameworks/frameworks.go) combine recognized frameworks with `+` or use the language default. They group source patterns and cannot identify the runner that actually executed a test.

## Go helper boundaries

Go resolution uses tracked module declarations and import bindings. A helper can forward checks through the active testing handle. The evidence may point into the helper body. Shadowed imports, ambiguous definitions and unsupported bodies can leave the caller unresolved.

## Reading the stage breakdown

Each language and framework row has a `stages` map. Its counts partition the declarations, including ones with no limitations. The affected entries also carry their individual `stage`. thinmint chooses the first applicable category in the following order.

| Stage | Interpretation |
| --- | --- |
| parse_loss | The declaration contains, overlaps or reads a binding from a syntax error or missing node. It is not lowered and is never paired across revisions. |
| skipped | The declaration is skipped. |
| no_checks | thinmint has no recognized checks. Inspect setup-only parents and unsupported frameworks separately. |
| assertion_roles | At least one assertion has unresolved semantics. |
| incomplete_graph | A check is visible but a call, setup or another graph edge remains incomplete. |
| analysis_limit | Graph construction succeeded but subsequent analysis recorded a limitation. |
| modeled | No limitation was reported. thinmint can still miss an important weakness. |

The stage describes evidence availability. It cannot establish which missing fact would change the result. The overlapping reasons and their source sites remain available. Declarations thinmint never discovered are outside the breakdown.

## Operation evidence

The diagnostics report includes [operation observations](operation-observations.md) even for quiet tests. Each row identifies the declaration, producing call and optional check. A check can link to multiple calls. Each link belongs to the test that makes the check. A subtest can check a result produced by its parent without adding a check to the parent or a sibling. The row's `complete` flag describes the set of uses of this particular call. An `uncertain` link is a possible connection only.

Within each language and framework, compare `traced_checks` to `checks` for distinct recognized checks with at least one link, including possible links. Compare `closed_operations` to `operations` for local completeness. `execution_only` counts closed discarded calls without a modeled check. The `independent`, `dependent` and `unknown` counts cover individual links with a check. They can exceed the number of assertions in total. None of these counts measures correctness.
