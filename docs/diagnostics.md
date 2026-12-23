# Investigate incomplete analysis

Run `thinmint scan --format json` from the project root and inspect its top-level `diagnostics` [breakdown](../internal/engine/diagnostics.go).

Read `languages` first. Each language contains framework groups. For example, `languages.go.testing.reasons` counts the declarations affected by each limitation in that group. Select a common cause, then inspect the matching entries in `affected`. Each entry includes the declaration, check count and first known site of each cause, which can be in a helper file. Declaration-level limitations and query limits point to the declaration. Lines and columns are one-based.

- `tests` counts selected declarations including statically expanded rows. Use positional paths or `--changed REV` to narrow the population. The group limit leaves these counts intact.
- `unresolved_tests` counts declarations marked incomplete while lowering the graph. A test with unresolved calls can still have recognizable checks. Calls in expressions can produce unknown values without making a whole declaration incomplete.
- `unrecognized` counts non-skipped declarations with no recognized checks. These can be setup-only parents of subtests, unsupported assertion styles or genuinely unguarded tests.
- `run.unknowns.open` counts, for each rule, what its open answers wait for: a fact, a guard (`complete ...`), a part of the model that is not complete, or a limit. An answer that another part of the rule decides is not open.
- `reasons` counts recorded causes. Several can overlap, and a reason can recur at distinct sites in one declaration. Query truncation and unpaired revision comparisons appear even for complete graphs. Inspect `run.warnings` for individual rule budgets and file-level problems. A file with parse loss warns with the number of declarations that contain the loss or read a binding from a lossy statement. Recovery can leave declarations after an unbalanced delimiter undiscovered, so the count can be zero.
- `run.unknowns` counts why rules could not decide. `unevaluated use of the observed result` means that a replacement value was found for T701 or T703 but another operation receives the result, or may receive it, and might reject the value. The matching warning names the line.

A broad expected-failure check alone does not trigger [T626](../rules/origins.yaml). The analysis needs a second call or a second exit that is known to fail. A call it cannot follow leaves the rule unknown. When there is only one call, the check appears in diagnostics as “broad failure, single opaque call”.

When available, `shapes` breaks down a cause by how the call result is used, receiver, target resolution and whether the callee is tracked. Inspect the [recorded shape](../internal/graph/model.go) in the affected declaration. These counts describe representative sites per cause. They can undercount repeated calls.

[Framework labels](../internal/graph/framework.go) combine recognized frameworks with `+` or use the adapter default. They group source patterns and cannot identify the runner that actually executed a test.

## Go helper boundaries

Go resolution uses tracked module declarations and import bindings. A helper can forward checks through the active testing handle. The evidence may point into the helper body. Shadowed imports, ambiguous definitions and unsupported bodies can leave the caller unresolved.

## Reading the stage breakdown

Each language and framework row has a `stages` map. Its counts partition the declarations, including ones with no limitations. The affected entries also carry their individual `stage`. thinmint chooses the first applicable category in the following order.

| Stage | Interpretation |
| --- | --- |
| parse_loss | The declaration contains, overlaps or reads a binding from a syntax error or missing node. It is not lowered and is never paired across revisions. |
| not_read | A defect in thinmint stopped the reading of the declaration. Its cause says what happened, `run.errors` names the file, and the scan ends with exit code 2. It is never paired across revisions. |
| skipped | The declaration is skipped. |
| no_checks | thinmint has no recognized checks. Inspect setup-only parents and unsupported frameworks separately. |
| assertion_roles | At least one assertion has unresolved semantics. |
| incomplete_graph | A check is visible but a call, setup or another graph edge remains incomplete. |
| analysis_limit | Graph construction succeeded but subsequent analysis recorded a limitation. |
| modeled | No limitation was reported. thinmint can still miss an important weakness. |

The stage describes evidence availability. It cannot establish which missing fact would change the result. The overlapping reasons and their source sites remain available. Declarations thinmint never discovered are outside the breakdown.

## Operation evidence

The diagnostics report includes [operation observations](operation-observations.md) even for quiet tests. Each row identifies the declaration, producing call and optional check. A check can link to multiple calls. The row's `complete` flag describes the set of uses of this particular call. An `uncertain` link is a possible connection only.

Within each language and framework, compare `traced_checks` to `checks` for distinct recognized checks with at least one link, including possible links. Compare `closed_operations` to `operations` for local completeness. `execution_only` counts closed discarded calls without a modeled check. The `independent`, `dependent` and `unknown` counts cover individual links with a check. They can exceed the number of assertions in total. None of these counts measures correctness.
