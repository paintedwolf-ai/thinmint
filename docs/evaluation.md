# Local review studies

thinmint findings are review suggestions. Use `cmd/thinmint-eval` locally to measure
how often the queue surfaces a missing behavioral distinction and what it
misses. No labels, benchmark projects or reports belong in the repository.
The utility never scans or runs projects. It reads private inventories and
reviews from files you explicitly name.

## Freeze the study

Use clean, authorized local snapshots. Record revisions, content hashes,
path selection, build and catalog digests, worker counts, diagnostics and
analysis limits before tuning. Hold out entire repository lineages. Keep
forks, generated copies, repeated examples and related modules on the same
side. Include development and holdout examples for each supported language
and framework. Report missing strata. Do not tune on a disclosed holdout.

Build the two commands from thinmint's root into an existing private directory
outside any checkout. In this example, `STUDY` and `TARGET` are absolute paths.

```sh
umask 077
go build -o "$STUDY/thinmint" .
go build -o "$STUDY/thinmint-eval" ./cmd/thinmint-eval
(cd "$TARGET" && "$STUDY/thinmint" scan --format inventory > "$STUDY/units.jsonl")
```

Use the full unfiltered inventory. A separate `--all` run can measure
observation-only rules. Never mix populations from different configurations.
Inspect scan warnings separately. A declaration omitted because a file could
not be parsed must not count as a quiet test.

Create a plan object in the study directory. Substitute the actual lowercase
SHA-256 digest of the evaluated catalog, repository ID, revision and lineage.
Inventory paths resolve relative to the plan file. Use a single plan to
check development and holdout separation when both inventories are available.

```json
{
  "catalog": "0000000000000000000000000000000000000000000000000000000000000000",
  "projects": [
    {
      "repository": "example",
      "revision": "pinned-revision",
      "lineage": "example-family",
      "split": "development",
      "inventory": "units.jsonl"
    }
  ]
}
```

A unit includes path, one-based line, declaration identity, language,
framework, file SHA-256 (`source_hash`), tier and matching rule IDs (`rules`).
Leave the framework empty when unresolved. The sampler rejects a repository,
lineage or source hash shared by both splits. Manually check near duplicates.
Inconsistent file hashes in one snapshot and duplicate declaration identities
are errors.

With `--changed BASE`, a unit for a paired declaration also carries `delta`:
the checks `retained`, `added` and `removed` relative to its base
declaration. The counts use the same check comparison as the change rules:
a check equals another with the same kind and operand keys, counted as a
multiset, so reordering checks retains them. `sources_changed` is true when
production source of a supported language differs between the two
revisions: any file that is not a test file, and the code outside test
declarations in Rust files outside a Cargo `tests` directory. Tracked text fixtures and integration test support do not count. `complete` is
false when either side has unresolved analysis that can hide checks, so the
counts cover only recognized checks. Added, ambiguous and unpaired
declarations and files with parse loss on either side have no `delta`.

A finding's `binding_key` identifies the value it binds by kind, operation,
inputs and resolved target. Unlike the run-local `binding`, the same value
keeps its key in another revision of the declaration, so findings can be
compared across `scan --at` reports. Redaction replaces it with a run-local
token.

## Draw and blind

```sh
cd "$STUDY"
./thinmint-eval sample plan.json > sample.json
./thinmint-eval blind plan.json > blind.jsonl
```

The sample is private. Only the blind sheet and corresponding source context
go to reviewers. Hash ordering uses SHA-256 of an ordered tuple with each
UTF-8 field prefixed by its eight-byte big-endian byte length. Fields are
`thinmint-study-1`, repository identity, revision, path and `line:declaration`.
Take the first cases in each split, language and tier without replacement.
Each row records inclusion probability as selected divided by population.

| Split | High | Medium | Low | Quiet | Unresolved |
|---|---:|---:|---:|---:|---:|
| development | all | all | 100 | 100 | 20 |
| holdout | 50 | 50 | 50 | 50 | 20 |

Use all available rows below those limits. Skipped cases stay in the frame
digest but are excluded from review. Inventory-only warnings remain outside
this denominator. Compare confirmed losses and intentionally hard cases
separately from randomized samples.

## Independent review

Two humans independently fill separate copies of the same blind JSONL.
Keep immutable case fields. Set a single distinct `reviewer` ID per sheet,
record `context` (the implementation and nearby tests), the `distinction`
at issue, `rationale` and a concrete `counterexample` for actionable cases.
Inspect the expected behavior before revealing findings. After this blind
phase compare the reasoning with the scanner evidence. Use one final
`label` per declaration.

- **actionable** means a plausible defect could pass and a behavioral change
  or consolidation would improve the suite.
- **intentional** means the existing checks meet the contract.
- **incorrect** means the scanner made an invalid structural claim.
- **uncertain** means evidence is insufficient.

```sh
./thinmint-eval score plan.json first.jsonl second.jsonl > result.json
```

The tool rejects duplicate, missing, foreign or stale cases and identical
reviewer IDs. IDs alone cannot establish independent human review. Keep
raw agreement and differences. Disagreements count as uncertain in the
initial report. Record any later human adjudication separately with the
source evidence. Never substitute machine judgments.

## Interpretation

Each matrix cell counts declarations, grouped by split, repository, language
and tier. Rule slices describe the same cases, so overlapping cells cannot
be summed. The denominator includes uncertain judgments. Inspect the
incorrect and intentional counts separately. An actionable case can contain
an incorrect secondary finding. Audit each rule's actual evidence before
assigning it credit.

Cell intervals use an unweighted Wilson 95% interval. Pooled estimates use
inverse inclusion weights. For two or more lineages the utility resamples
whole lineages 2,000 times with a fixed seed to estimate percentile
intervals. Few independent lineages imply weak estimates. Quiet actionable
cases identify missing mechanisms. These estimates describe reviewed yield.
Estimating recall also requires a defensible labeled sampling frame.

Keep initial rules observational until representative reviews establish
their value. Human release review requires at least two independent lineages
and a natural example per promoted mechanism. Use at least 30 cases and
90% actionable for high, 30 and 70% for medium, 20 and 40% for low with a
higher rate than matched quiet controls. These criteria never gate a scanned
project's build. Review any structural errors regardless of the measured rate.

For cost comparisons run five clean processes each at one and six workers
on the same tree. Retain median wall time, peak resident memory, diagnostic
and truncation counts, output hashes and toolchain versions. Investigate any
loss of recognized input, divergent worker results or a doubling of baseline
costs. Do not hide missing cases to improve timing.

## Strengthened-test pairs

`thinmint-eval pairs PAIRS` scores strengthened tests from saved reports.
Each JSONL row names a lineage, repository, language, commit, first parent,
the declaration's path and label, its `delta` from
`scan --at COMMIT --changed PARENT --format inventory`, and full JSON reports
of both commits as `before` and `after`, relative to the pairs file. A row is
rejected unless production source changed, no check was removed and at least
one was added.

A pair is flagged when any finding reports on the declaration at the parent.
It is matched when at least one parent finding has no finding with the same
rule and `binding_key` at the commit. Calibrated counts ignore observation
rules. Rates are equal-lineage means with a whole-lineage bootstrap interval.
Burden is groups per 100 declarations in the distinct parent reports. A
surface with fewer than 30 pairs is marked insufficient.

## Comparing two versions

Freeze a sampling frame independently of both analyzers. Include skipped, undiscovered, unresolved and quiet declarations. Keep related packages, forks and copies in a single lineage. Use older tuning examples for development and reserve fresh projects for independent review. Keep revision pairs separate from ordinary scans.

First label the intended distinction without exposing either version's results. Then verify that each witness actually identifies it. A different problem in the same test earns no credit. Report changes to recognition, supported evidence, missed issues and review burden separately. Calculate the paired change in actionable cases per 100 sampled declarations within each lineage and give each lineage equal weight. Resample whole lineages together across versions. Report any lost opportunities, disagreement and unsupported strata alongside the aggregate. An inconclusive comparison cannot justify promotion.
