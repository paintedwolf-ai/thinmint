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

Build thinmint and [thinmint-eval](../cmd/thinmint-eval) into a private directory
outside any checkout. From the target root, save the output of
`thinmint scan --format inventory` there as JSONL.

Use the full unfiltered inventory. Never mix populations from different configurations.
Inspect scan warnings separately. A declaration omitted because a file could
not be parsed must not count as a quiet test.

Create a JSON [study plan](../internal/evaluation/sample.go) with the evaluated
catalog's lowercase SHA-256 digest and one entry per project. Record each
repository, revision, lineage, split and inventory path. Relative paths
resolve from the plan. Include both splits so the sampler can check for
leakage. See the [review example](../cmd/thinmint-eval/main_test.go) for a complete plan and score.

The sampler rejects repositories, lineages or source hashes shared across
splits, inconsistent file hashes within a snapshot and duplicate declaration
identities. Check near duplicates manually.

With `--changed BASE`, paired declarations carry a `delta` counting retained,
added and removed checks. Matching uses check kind and operand keys.
Reordering preserves checks and repeated checks count separately. Parse
loss on either side prevents pairing. When `complete` is false, unresolved
analysis may hide checks.

For comparisons across revisions, use the finding's `binding_key` when
available. It describes the operation, inputs and resolved target. The
shorter `binding` token is local to a run.

## Draw and blind

From the study directory, save `thinmint-eval sample plan.json` privately
and use `thinmint-eval blind plan.json` to produce the review sheet.

Give reviewers only the blind sheet and corresponding source context.
The [sampler](../internal/evaluation/sample.go) uses deterministic hash ordering
within each split, language and tier. Inclusion probability is the number
selected divided by the population.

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

Score both sheets with `thinmint-eval score plan.json first.jsonl second.jsonl`.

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

History provides a second signal. When developers add checks alongside a
production change, look for earlier findings that disappear. The production
edit can be unrelated, so inspect the diff before crediting a rule.

A **pair** is a declaration paired by thinmint between a non-merge commit and
its first parent where all of the following hold, as reported by
`scan --at COMMIT --changed PARENT --format inventory`:

1. `delta.sources_changed` is true: production source of a supported
   language differs between the commits.
2. `delta.removed` is zero: every parent check has an equal check after.
3. `delta.added` is at least one.
4. A `delta` is present, so the declaration is paired without ambiguity and
   neither side has parse loss.

A pair is **flagged** if the parent report contains a finding on the
declaration. It is **matched** if the count for at least one rule and
binding key falls. The [scorer](../internal/evaluation/pairs.go) counts
duplicates. Calibrated scores exclude observation rules. Always report both
rates with **burden**, the number of finding groups per 100 declarations
across distinct parent reports for that lineage and language. Burden uses
the whole reports, including other languages.

A match alone cannot show which change removed a finding. Check for changes
in resolution or binding identity. An incomplete delta still qualifies, so
report how many pairs may be missing checks. Input changes alone do not
qualify. Pair scores cannot promote a rule.

Scores are computed per lineage and averaged with equal lineage weight. The
interval resamples whole lineages 2,000 times with a fixed seed. Keep forks,
vendored copies and generated variants in their origin's lineage. Treat a
surface with fewer than 30 pairs as insufficient evidence in either
direction, and keep holdout lineages unscanned until a candidate is frozen.

### Reproduce on a public repository

Pin a public repository and record the history range, binary and policy
digests. Use one configuration for all revisions. Keep reports outside
the repository and never run its hooks or build steps.

1. For each non-merge commit with a parent, collect the comparison
   inventory described above. Record failures separately and retain warnings.
2. For qualifying declarations, save full, unfiltered JSON reports for both
   revisions using `thinmint scan --at REV --format json`. Reuse one report
   per revision. Redacted tokens cannot identify bindings across scans.
3. Write one [pair record](../internal/evaluation/pairs.go) per declaration
   to JSONL. Report paths resolve relative to that file. Verify the history
   and report provenance yourself. The scorer reads the supplied records
   without consulting Git.
4. Run `thinmint-eval pairs PAIRS.jsonl` for per-language and overall scores.
   See the [paired example](../pairs_test.go) for the full data flow.

## Comparing two versions

Freeze a sampling frame independently of both analyzers. Include skipped, undiscovered, unresolved and quiet declarations. Keep related packages, forks and copies in a single lineage. Use older tuning examples for development and reserve fresh projects for independent review. Keep revision pairs separate from ordinary scans.

First label the intended distinction without exposing either version's results. Then verify that each witness actually identifies it. A different problem in the same test earns no credit. Report changes to recognition, supported evidence, missed issues and review burden separately. Calculate the paired change in actionable cases per 100 sampled declarations within each lineage and give each lineage equal weight. Resample whole lineages together across versions. Report any lost opportunities, disagreement and unsupported strata alongside the aggregate. An inconclusive comparison cannot justify promotion.
