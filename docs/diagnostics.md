# Investigate incomplete analysis

Run from the root of a tracked project. The diagnostics format emits a single JSON object and works with the bundled policy or an explicit rules file.

```sh
thinmint scan --format diagnostics --redact > diagnostic-summary.json
thinmint scan --format diagnostics > local-diagnostics.json
```

Read `languages` first. Each language contains framework groups. For example, `languages.go.testing.reasons` counts the declarations affected by each limitation in that group. Select a common cause, then inspect the matching entries in `affected`. Each entry includes the declaration, check count and first known site of each cause, which can be in a helper file. Declaration-level limitations and query limits point to the declaration. Lines and columns are one-based.

- `tests` counts selected declarations including statically expanded rows. Use positional paths or `--changed REV` to narrow the population. Visibility settings such as `--limit` and `--severity` affect the run's finding counts only.
- `unresolved_tests` counts declarations marked incomplete while lowering the graph. A test with unresolved calls can still have recognizable checks. Calls in expressions can produce unknown values without making a whole declaration incomplete.
- `unrecognized` counts non-skipped declarations with no recognized checks. These can be setup-only parents of subtests, unsupported assertion styles or genuinely unguarded tests.
- `reasons` counts each declaration once per cause. Causes overlap. Query truncation and unpaired revision comparisons appear even for complete graphs. Inspect `run.warnings` for individual rule budgets and file-level problems. A file with parse loss warns with the number of declarations that contain the loss or read a binding from a lossy statement. Recovery can leave declarations after an unbalanced delimiter undiscovered, so the count can be zero.

Framework groups use recognized module imports, with multiple matches joined by `+`. thinmint groups Testify, NumPy, Tape, pytest, unittest, Vitest, Playwright, Jest globals, Mocha, Bun and Node test imports. Otherwise it labels the adapter family as `testing`, `python-test`, `js-test` or `rust-test`. The labels are also available in inventory records. They describe source syntax and do not identify which runner actually executed a test.

Keep the full report private. Redaction pseudonymizes file paths, declaration names, warnings and digests while preserving the fixed framework taxonomy, cause categories and locations.

## Go helper boundaries

thinmint reads tracked `go.mod` files as support inputs and uses a leading module directive to resolve same-module package imports, including explicit aliases. A supported imported assertion helper is an exported function with a first parameter of type `testing.TB` or `*testing.T`, no return values and a body lowered to checks, optionally using `Helper()`. thinmint binds arguments at each call and attributes the underlying checks to the helper's source. The package name must match the last import path component. Nested modules, ambiguous definitions, shadowed aliases and unsupported bodies remain opaque. thinmint never invokes the Go toolchain in a scanned project or fetches its modules.

With [optional compiler bindings](resolution.md), thinmint can also resolve selected production calls. A new binding can expose another unsupported operation. Compare unresolved counts and observed checks together when comparing modes.

The inventory tier also includes declarations with no recognized checks or query limitations. In contrast, the run's unresolved count measures incomplete lowering. Keep the counts separate. For example, a setup-only parent with no checks can have a complete graph. Use the affected declaration and reason sites to inspect the binding that blocked a claim. Independent local findings can coexist with an incomplete graph.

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

`quiet_complete` lists non-skipped declarations with no finding whose production operations are all complete and certain, grouped by language and strongest established observation kind (`execution`, `presence`, `type`, `cardinality`, `membership`, `projection`, `relationship`, `effect`, `equality`). Inventory records also carry `strongest`, the strongest established kind per complete production result. Both views are a census and emit no findings.
