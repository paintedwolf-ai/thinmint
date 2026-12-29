# CI Integration Contract

`thinmint` is a local, read-only static analyzer. It inspects Git checkouts and
objects without executing scanned code, installing dependencies, or writing to
the repository.

## Pipeline Contract

The bundled catalog is advisory, even with `--gate`. No bundled finding
can cause exit `1`, regardless of priority. To block on findings, pass
`--gate` and a trusted `--rules-file` policy containing rules with `gate: true`.
This policy replaces the bundled rules and keeps the bundled predicates. With either catalog, `--gate` also checks
whether requested paths were analyzed.

### Exit Status

| Exit code | Meaning |
|---|---|
| `0` | Neither failure condition below occurred. A scan can still contain findings and incomplete tests. |
| `1` | `--gate` was requested and a complete declaration has an unacknowledged `cannot_fail` finding without assumptions from a rule declaring `gate: true` (under `--changed BASE`, only findings [proven absent](analysis.md#finding-identity) at `BASE` fail the gate). |
| `2` | Invalid arguments, unknown revision, unreadable rules or acknowledgements, or fatal I/O error. Also `--gate` with a named path that [was not analyzed](analysis.md#paths) (including an explicitly named unsupported file or a wholly unsupported directory/checkout), a selected source that may contain tests but could not be read or parsed (subject to the change filter below), or lost discovery under `--changed` (even if other paths were clean). |

Under `--changed`, an unreadable file alongside readable tests does not
by itself block the gate if it was unreadable at **the same path** in the
base, the content digests match and the file has not entered possible
runner selection. A settings change can bring an excluded path into scope
even if the file has no readable tests or cannot be parsed at all.
A file containing a literal NUL byte has a digest. A file above 4 MiB has none.
Naming an unreadable test file explicitly still requests analysis
even if its bytes match the base.

Syntax damage can reach a test through a shared declaration in another
file. If every test in a file becomes unreadable this way, coverage is
incomplete even with `--direct` and unchanged test source. A damaged test
file with no surviving declarations also lacks coverage.

Moving a test file with a literal NUL byte, or one where syntax
errors reach every test, leaves the gate incomplete even on an exact
rename. The path can affect which tests the runner registers, and the
bytes alone cannot establish that registration stayed the same.

For a unique exact move within a language surface, thinmint compares
discovery with the file at its old path. A rename can stop matching the
runner's file settings and produce an exclusion warning. An existing
unresolved registration moving with its owner does not by itself make
coverage incomplete. But if a rename or settings change brings a previously
excluded file into possible runner selection, its unresolved registrations
count as gaps even with `--direct`. A copy cannot inherit prior coverage.

An unchanged test can acquire a new path through helpers to a call that
might register another test. If thinmint cannot resolve that call, the
changed gate reports incomplete coverage even with `--direct`. A different
test already reaching the same call does not cover the new path.
Thinmint compares the whole intervening helper, so an edit inside it
can reopen the gap even when the call looks the same. It can follow a
unique whole-file move or align calls inside an unchanged top-level
function after a layout edit. It cannot align individual methods inside
an edited class.

Each Git listing is limited to 250,000 entries, 32 MiB total and 64 KiB per
entry, including metadata and NUL terminators. These limits apply before
filtering paths, including untracked listings and comparisons with earlier
commits. Exceeding a limit stops the scan with exit 2 and no report.
The [indexing limits](analysis.md#indexing-limits) apply to each file and
to the entire scan. Exceeding a per-file graph, lowering work, graph turnover
or evaluation visit limit records that file (including in the base revision)
in `run.unanalyzed_paths` and discards its partial results while other files
continue: the scan exits 0 without `--gate`, or 2 with `--gate` unless a
proven blocker fails the gate with exit 1. Exceeding a whole-scan syntax
storage or Git listing limit, or an interrupted parse, stops the scan with
exit 2 and no report.
Parser working memory, temporary conversion data and retained trees can
contribute to peak memory across files.

A proven blocker takes precedence over an incomplete gate and exits `1`.
The Markdown summary then reports both the failure and the incomplete analysis.
Otherwise the gate exits `2` when an eligible rule cannot finish a required
evaluation. This can happen if the rule exceeds its evaluation budget,
fails to reproduce a proof or omits matches beyond the first 32. It also
applies when such a cut at the base prevents a decision on a current
unacknowledged finding, or when an incomplete base comparison prevents a
decision on an unacknowledged eligible finding without assumptions in an
edited declaration (modified, not moved; recorded as `base comparison incomplete`).
Declarations with an ambiguous base pairing and untouched declarations are not included.
Acknowledging the displayed matches cannot account for omitted ones.
Shortened evidence and cuts on advisory rules do not block the gate.

For commit hooks and CI in mixed repositories, use `--changed BASE` on the
repository or a directory with supported source. Changes confined to unrelated
files can yield an empty selection. Filter explicit file arguments to recognized
source, configuration or import inputs. Naming a file such as `README.md`
directly asks thinmint to analyze it and makes the gate incomplete.

| Path | Example | Effect |
|---|---|---|
| analyzed | a tracked test file or a directory containing one | findings decide between `0` and `1` |
| nothing to analyze | production source, a recognized support file, a directory with supported source but no tests | none |
| not analyzed | an unrecognized file, a directory without supported source, an excluded directory or an unreadable, untracked or unparsable test | `2` |

A passing gate can include unresolved tests. Text and Markdown show their count
against the total selected. Findings in unresolved tests cannot block.
Ordinary advisory text stays quiet about routine uncertainty. JSON records
the count in
`run.unresolved_tests`. The `newly_unresolved` list covers only paired tests
that were complete at the base and became unresolved. Added tests have
no such transition. Keep the command and exit status alongside the report.

The Markdown summary distinguishes an empty selection from a pass or an
incomplete scan. Each explicit target is checked separately.

Without `--gate` a path that was not analyzed is a warning and the scan exits `0`.
A path that does not exist exits `2` in both modes, so leave deleted files out of
the list.

A finding in an incomplete declaration remains advisory. This does not
exempt complete declarations in the same file. Display filters such as
`--limit` do not affect which findings block. Markdown lists all blockers
separately from its filtered tables. Its group count includes retained
context even when the change tables omit untouched declarations. Text
marks blocking IDs individually, including those grouped under another rule.
JSON and SARIF keep the requested display filters and list hidden blocker
IDs and locations on standard error. A SARIF upload alone therefore omits
those locations. Keep the job log or omit display filters when uploading.
In text, Markdown and logs, a path that needs escaping appears as a quoted
Go string. SARIF locations use relative URIs.

### Streams and Git History

- **Standard output** carries the report only (`text`, `json`, `sarif`, or `markdown`).
- **Standard error** carries actionable notices (scanner errors, unanalyzed paths, unsupported targets) and error messages. Markdown places coverage notices in the report so they appear once. A clean scan with no notices writes nothing to standard error.
- **SARIF** sets `executionSuccessful` to false and includes an error notification for a scanner failure or an incomplete requested gate, even when a blocker takes precedence on exit. A blocking finding alone or an unresolved test can still have successful execution.
- **JSON** records the effective request in `run.request` (repository-relative `paths`, `severity`, `rules`, `explain` and `direct`) and unanalyzed paths in `run.unanalyzed_paths`. Each entry in `run.gate_cuts` names the path, line, rule and reason for an unfinished gating search or incomplete or capped base comparison. These entries and `run.errors` and `run.unanalyzed_paths` are independent of `run.warnings` and survive filtering. A scan of the whole repository lists files that may hold unrecognized tests in `run.possible_tests`. A file in which thinmint itself failed is in `run.errors`, and the scan exits 2 with or without `--gate`, unless the gate fails for a finding. A defect in one test leaves the others analyzed, and no finding of that test fails the gate. This does not hold for a stack overflow or for a lack of memory: either ends the whole scan without a report, and only the limits on the work for one test prevent it.
- `--changed BASE` reads Git objects directly (`rev-parse`, `ls-tree`, `cat-file`). A pipeline needs Git history containing `BASE` (e.g. `fetch-depth: 0` or fetching the base commit) and needs **no build** of the scanned project.

## Reference Pipelines

Each pipeline pins the `thinmint` binary by SHA-256 digest and scans only the
change (`--changed BASE`).

### 1. Advisory with SARIF

Reports findings as code-scanning annotations (`warning` for `cannot_fail`,
`note` for `admits`). Findings alone do not fail this job. If the scanner
fails after writing a report, the upload still runs and the scan step
keeps its failure status. A refusal before a report is written skips
upload. This example uses `jq` to check the report envelope and a
[status condition](https://docs.github.com/en/actions/reference/workflows-and-actions/expressions#status-check-functions)
to allow upload after a failed step.

```yaml
- name: Verify thinmint binary digest
  run: echo "<sha256-digest>  ./thinmint" | sha256sum -c -
- name: Scan changed tests (SARIF)
  id: scan
  shell: bash
  run: |
    report=$(mktemp -d "$RUNNER_TEMP/thinmint.XXXXXXXX")/report.sarif
    rc=0
    ./thinmint scan --changed "${{ github.event.pull_request.base.sha }}" --format sarif . > "$report" || rc=$?
    if jq -es 'length == 1 and .[0].version == "2.1.0" and (.[0].runs | type == "array" and length > 0)' "$report" >/dev/null; then
      echo "report=$report" >> "$GITHUB_OUTPUT"
    elif (( rc == 0 )); then
      exit 2
    fi
    exit "$rc"
- name: Upload SARIF with host action
  if: ${{ !cancelled() && steps.scan.outputs.report != '' }}
  uses: github/codeql-action/upload-sarif@<pinned-commit-sha>
  with:
    sarif_file: ${{ steps.scan.outputs.report }}
```

### 2. Advisory with Job Summary

Writes a deterministic Markdown change summary listing new findings by claim
class, resolved findings, newly unresolved tests, and acknowledgement counts.
Each finding includes supporting evidence and any validated alternative.
For clipped details or assumptions, the row includes a finding ID.
To retrieve the full evidence, run `thinmint explain --changed BASE --direct ID`
on the same checkout with the same base and policy options (such as
`--rules-file`) used in the scan below. The advisory job omits `--gate`, so
findings do not fail it.

```yaml
- name: Verify thinmint binary digest
  run: echo "<sha256-digest>  ./thinmint" | sha256sum -c -
- name: Summarize changed tests
  run: ./thinmint scan --changed "${{ github.event.pull_request.base.sha }}" --direct --format markdown . >> "$GITHUB_STEP_SUMMARY"
```

### 3. Gating with Base-Revision Acknowledgements

Fails the job (exit `1`) only on new, unacknowledged `cannot_fail` findings from
eligible rules. Commit a trusted policy to `.ci/thinmint-rules.yaml` on
the base branch first. Read both the policy and optional acknowledgements
from the **base** revision so a pull request cannot silence its own findings.

```yaml
- name: Verify thinmint binary digest
  run: echo "<sha256-digest>  ./thinmint" | sha256sum -c -
- name: Gate changed tests with base policy
  shell: bash
  run: |
    ack_args=()
    git show "${{ github.event.pull_request.base.sha }}:.ci/thinmint-rules.yaml" > "$RUNNER_TEMP/thinmint-rules.yaml"
    if git cat-file -e "${{ github.event.pull_request.base.sha }}:.ci/thinmint-ack.yaml" 2>/dev/null; then
      git show "${{ github.event.pull_request.base.sha }}:.ci/thinmint-ack.yaml" > "$RUNNER_TEMP/base-ack.yaml"
      ack_args=(--acknowledged "$RUNNER_TEMP/base-ack.yaml")
    fi
    if ./thinmint scan \
      --changed "${{ github.event.pull_request.base.sha }}" \
      --direct \
      --rules-file "$RUNNER_TEMP/thinmint-rules.yaml" \
      --gate \
      --format markdown \
      "${ack_args[@]}" \
      . > "$RUNNER_TEMP/thinmint-summary.md"; then
      rc=0
    else
      rc=$?
    fi
    if [ -s "$RUNNER_TEMP/thinmint-summary.md" ]; then
      cat "$RUNNER_TEMP/thinmint-summary.md" >> "$GITHUB_STEP_SUMMARY"
    fi
    exit "$rc"
```

## Acknowledgements

Operators pass an explicit YAML or JSON file or directory with `--acknowledged PATH`.
The current and base bundles each allow up to 128 modules, 1 MiB per file
and 8 MiB total. Exceeding any limit stops the scan with exit 2 and no report.
`thinmint` never discovers or loads configuration from the scanned checkout.

```yaml
schema: thinmint.ack/v1
acknowledged:
  - id: "<stable-finding-id>"
    reason: "Intentional smoke test covering process startup."
```

Acknowledged findings are omitted from text output, retained in JSON and SARIF
with their reason (as a SARIF `external` suppression), and never fail `--gate`.
If a matching ID belongs to a row without stable inputs, thinmint warns and
leaves the finding visible and eligible for normal gate decisions. That entry
matched a displayed ID, so it is not stale.
A full scan with complete coverage reports unmatched entries as stale without
changing exit status. Staleness is withheld for a revision comparison, a
partial selection, an unanalyzed target or a syntax gap in a supported source.
An intact test next to a syntax error can still have acknowledged findings
and can still block the gate. Unrelated files in a mixed tree do not prevent
full coverage of the supported tests.

With `--changed BASE`, entries absent from the same path at `BASE` are reported as
added. If the file at `BASE` is malformed or unreadable, a warning says so and no
additions are reported. This does not change exit status, so a change can repair
the file.

## Rollout

1. Start with an **advisory** pipeline (SARIF or Markdown summary) without `--gate`.
2. Select trusted rules, set `gate: true` and verify what they would block on pull requests.
3. Record intentional exceptions in an operator-managed acknowledgement file.
4. Enable `--gate` with the trusted `--rules-file`, `--changed BASE --direct` and base-revision acknowledgements.

## What `thinmint` Will Not Do

- Never posts PR comments or uploads reports itself; the host workflow owns publishing.
- Never discovers or auto-loads rules, framework tables, or acknowledgements from the scanned checkout.
- Never executes, builds, or modifies the scanned repository or runs its test suite.
