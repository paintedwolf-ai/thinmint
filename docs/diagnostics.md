# Investigate incomplete analysis

Run `thinmint scan --format diagnostics` from the project root for a single [JSON breakdown](../internal/engine/diagnostics.go). Add `--redact` to hide private identifiers.

Read `languages` first. Each language contains framework groups. For example, `languages.go.testing.reasons` counts the declarations affected by each limitation in that group. Select a common cause, then inspect the matching entries in `affected`. Each entry includes the declaration, check count and first known site of each cause, which can be in a helper file. Declaration-level limitations and query limits point to the declaration. Lines and columns are one-based.

- `tests` counts selected declarations including statically expanded rows. Use positional paths or `--changed REV` to narrow the population. The group limit leaves these counts intact. Rule and severity filters can change which declarations appear in `quiet_complete`.
- `unresolved_tests` counts declarations marked incomplete while lowering the graph. A test with unresolved calls can still have recognizable checks. Calls in expressions can produce unknown values without making a whole declaration incomplete.
- `unrecognized` counts non-skipped declarations with no recognized checks. These can be setup-only parents of subtests, unsupported assertion styles or genuinely unguarded tests.
- `reasons` counts recorded causes. Several can overlap, and a reason can recur at distinct sites in one declaration. Query truncation and unpaired revision comparisons appear even for complete graphs. Inspect `run.warnings` for individual rule budgets and file-level problems. A file with parse loss warns with the number of declarations that contain the loss or read a binding from a lossy statement. Recovery can leave declarations after an unbalanced delimiter undiscovered, so the count can be zero.

A broad expected-failure check alone does not trigger [T626](../rules/origins.yaml). The analysis needs a [second possible source of failure](../internal/graph/expected_failure.go). Without one, the check appears in diagnostics as “broad failure, single opaque call”.

When available, `shapes` breaks down a cause by how the call result is used, receiver, target resolution and whether the callee is tracked. Inspect the [recorded shape](../internal/graph/model.go) in the affected declaration. These counts describe representative sites per cause. They can undercount repeated calls.

[Framework labels](../internal/graph/framework.go) combine recognized frameworks with `+` or use the adapter default. They group source patterns and cannot identify the runner that actually executed a test.

## Go helper boundaries

[Go resolution](resolution.md) uses tracked module declarations and import bindings. A helper can forward checks through the active testing handle. The evidence may point into the helper body. Shadowed imports, ambiguous definitions and unsupported bodies can leave the caller unresolved.

Without a matching finding, the inventory can classify a declaration as unresolved for missing checks or query limitations alone. The run's unresolved count measures incomplete lowering. Keep the counts separate. For example, a setup-only parent with no checks can have a complete graph. Use the affected declaration and reason sites to inspect the binding that blocked a claim. Independent local findings can coexist with an incomplete graph.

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

The stage describes evidence availability. It cannot establish which missing fact would change the result. The overlapping reasons and their source sites remain available. Declarations thinmint never discovered require comparison with an independent source inventory.

## Operation evidence

The diagnostics report includes [operation observations](operation-observations.md) even for quiet tests. Each row identifies the declaration, producing call and optional check. A check can link to multiple calls. The row's `complete` flag describes the set of uses of this particular call. An `uncertain` link is a possible connection only.

Within each language and framework, compare `traced_checks` to `checks` for distinct recognized checks with at least one link, including possible links. Compare `closed_operations` to `operations` for local completeness. `execution_only` counts closed discarded calls without a modeled check. The `independent`, `dependent` and `unknown` counts cover individual links with a check. They can exceed the number of assertions in total. None of these counts measures correctness.

`quiet_complete` groups non-skipped declarations by language and strongest observation. It requires complete, certain production evidence and no finding that passes the rule and severity filters. Inventory records also carry `strongest` for individual production results. These summaries describe what the scanner recognized.
