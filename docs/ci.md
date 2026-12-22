# CI Integration Contract

`thinmint` is a local, read-only static analyzer. It inspects Git checkouts and
objects without executing scanned code, installing dependencies, or writing to
the repository.

## Pipeline Contract

### Exit Status

| Exit code | Meaning |
|---|---|
| `0` | Scan completed cleanly, or findings exist without `--gate`, or `--gate` found no gating findings (including `admits` findings, acknowledged findings, and unresolved tests). A named directory without test files counts as clean. |
| `1` | `--gate` was requested and at least one unacknowledged `cannot_fail` finding from a rule declaring `gate: true` is present (under `--changed BASE`, only findings whose stable identity was absent at `BASE` fail the gate). |
| `2` | Invalid arguments, unknown revision, unreadable rules or acknowledgements, or fatal I/O error. Also `--gate` with a named path that [was not analyzed](analysis.md#paths), even if other paths were clean. |

A proven gate failure takes precedence over an unanalyzed path, so a run with both
exits `1` and lists both. Name directories or test files. Production files and
untracked files yield no analysis and make the gate incomplete.

There is no threshold, count, or percentage flag. Gating is defined strictly by
rule metadata (`gate: true`), claim class (`cannot_fail`), acknowledgement
status, and absence at `--changed BASE`.

### Streams and Git History

- **Standard output** carries the report only (`text`, `json`, `sarif`, or `markdown`).
- **Standard error** carries summary counts, unanalyzed paths and error messages.
- **JSON** records the effective request in `run.request` (repository-relative `paths`, `severity`, `rules`, `explain` and `direct`) and unanalyzed paths in `run.unanalyzed_paths`.
- `--changed BASE` reads Git objects directly (`rev-parse`, `ls-tree`, `cat-file`). A pipeline needs Git history containing `BASE` (e.g. `fetch-depth: 0` or fetching the base commit) and needs **no build** of the scanned project.

## Reference Pipelines

Each pipeline pins the `thinmint` binary by SHA-256 digest and scans only the
change (`--changed BASE`).

### 1. Advisory with SARIF

Reports findings as code-scanning annotations (`warning` for `cannot_fail`,
`note` for `admits`). Never fails the job on findings.

```yaml
- name: Verify thinmint binary digest
  run: echo "<sha256-digest>  ./thinmint" | sha256sum -c -
- name: Scan changed tests (SARIF)
  run: ./thinmint scan --changed "${{ github.event.pull_request.base.sha }}" --format sarif . > thinmint.sarif
- name: Upload SARIF with host action
  uses: github/codeql-action/upload-sarif@<pinned-commit-sha>
  with:
    sarif_file: thinmint.sarif
```

### 2. Advisory with Job Summary

Writes a deterministic Markdown change summary listing new findings by claim
class, resolved findings, newly unresolved tests, and acknowledgement counts.
Never fails the job on findings.

```yaml
- name: Verify thinmint binary digest
  run: echo "<sha256-digest>  ./thinmint" | sha256sum -c -
- name: Summarize changed tests
  run: ./thinmint scan --changed "${{ github.event.pull_request.base.sha }}" --direct --format markdown . >> "$GITHUB_STEP_SUMMARY"
```

### 3. Gating with Base-Revision Acknowledgements

Fails the job (exit `1`) only on new, unacknowledged `cannot_fail` findings from
rules with `gate: true`. Reads the acknowledgement file from the **base**
revision so a pull request cannot silence its own gate failure unseen.

```yaml
- name: Verify thinmint binary digest
  run: echo "<sha256-digest>  ./thinmint" | sha256sum -c -
- name: Extract base acknowledgement file
  run: |
    if git cat-file -e "${{ github.event.pull_request.base.sha }}:.ci/thinmint-ack.yaml" 2>/dev/null; then
      git show "${{ github.event.pull_request.base.sha }}:.ci/thinmint-ack.yaml" > "$RUNNER_TEMP/base-ack.yaml"
    fi
- name: Gate changed tests
  run: |
    ack_args=()
    if [ -f "$RUNNER_TEMP/base-ack.yaml" ]; then
      ack_args=(--acknowledged "$RUNNER_TEMP/base-ack.yaml")
    fi
    if ./thinmint scan \
      --changed "${{ github.event.pull_request.base.sha }}" \
      --direct \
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

Operators pass an explicit YAML or JSON file with `--acknowledged PATH`.
`thinmint` never discovers or loads configuration from the scanned checkout.

```yaml
schema: thinmint.ack/v1
acknowledged:
  - id: "<stable-finding-id>"
    reason: "Intentional smoke test covering process startup."
```

Acknowledged findings are omitted from text output, retained in JSON and SARIF
with their reason (as a SARIF `external` suppression), and never fail `--gate`.
Entries that match no finding are reported as stale without changing exit status.

With `--changed BASE`, entries absent from the same path at `BASE` are reported as
added. If the file at `BASE` is malformed or unreadable, a warning says so and no
additions are reported. This does not change exit status, so a change can repair
the file.

## Rollout

1. Start with an **advisory** pipeline (SARIF or Markdown summary) without `--gate`.
2. Review findings on pull requests and verify what `--gate` would have blocked.
3. Record intentional exceptions in an operator-managed acknowledgement file.
4. Enable `--gate` with `--changed BASE --direct` and base-revision acknowledgements.

## What `thinmint` Will Not Do

- Never posts PR comments or uploads reports itself; the host workflow owns publishing.
- Never discovers or auto-loads rules, framework tables, or acknowledgements from the scanned checkout.
- Never executes, builds, or modifies the scanned repository or runs its test suite.
