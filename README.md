# thinmint

**What could go wrong and still pass your tests?** thinmint finds weak checks and shows how a change can weaken an existing test.

```python
def test_guest_cannot_delete_project(guest_client):
    response = guest_client.delete("/projects/42")
    assert (response.status_code == 403, "Expected forbidden")
```

Even a `200 OK` response passes this test. Python sees a nonempty tuple, which is always truthy, even when its first element is `False`. thinmint flags this as a high-severity finding (T405). Remove the parentheses so Python checks the status code and uses the message on failure.

```python
assert response.status_code == 403, "Expected forbidden"
```

thinmint uses Tree-sitter to parse your code, follows values into assertions and traces paths that can skip them. For other checks, it can try a concrete [counterexample](docs/substitutions.md) against every modeled constraint on the result. It reports the example only when all those checks accept it.

Run `thinmint scan` locally or `thinmint scan --changed HEAD` to review your changes. Analysis is read-only. It never runs your project, installs dependencies or asks an AI to judge your tests.

## How it works

- **Semantic analysis** — Identifies what assertions and operations mean.
- **Data-flow analysis** — Tracks values, dependencies and aliases.
- **Control-flow analysis** — Determines which execution paths can bypass checks.
- **Constraint analysis** — Determines what conditions a result must satisfy.
- **Counterexample generation** — Constructs alternative results and verifies them against modeled constraints.

## Install

The [release workflow](.github/workflows/release.yml) builds Linux and macOS binaries for amd64 and arm64. Verify the download against `SHA256SUMS` before making it executable.

For a tagged version, replace `VERSION` in `go install github.com/paintedwolf-ai/thinmint@VERSION`. Source builds require [Go 1.26.12 or newer](go.mod), CGO enabled and a C compiler for the Tree-sitter grammars. Run `go build -o thinmint .` from this checkout and put the binary on your PATH. Use `thinmint version` to identify the build, bundled catalog and grammars.

## Run locally

Run `thinmint scan` from the root of a Git project. From a subdirectory it reports that directory. Finding IDs and paths are relative to the repository root in both cases. Start with `thinmint scan --limit 20` for a short review or `thinmint scan --changed HEAD` for local changes. Use `thinmint scan --help` for all options. Choose a report with `--format`: `text`, `json`, `sarif` or `markdown`.

Bundled rules report observations for review. Priority suggests what to read first. Check the evidence against the intended behavior. A quiet result offers no assurance of correctness.

Text [groups repeated evidence](docs/analysis.md#repeated-evidence). For an individual proof, pass a finding ID (from `--format json` or from an assumption notice in text output) to `thinmint explain FINDING_ID` with the same checkout, policy and revision options, or run `thinmint explain --rule RULE PATH::TEST` to see why a rule matched or withheld. Put flags before positional arguments.

### Practical scope

- Put paths after flags to restrict reported declarations. thinmint still reads support definitions. It reads tracked working files, including staged additions, subject to [directory and file exclusions](docs/analysis.md#paths). A named path that cannot be analyzed is listed on stderr with the reason. Use a stable checkout.
- Add `--direct` to a comparison for added and modified declarations only.
- Filter by minimum group priority with `--severity medium` or select individual rules with repeated `--rule` flags.
- Set parser concurrency with `--workers` (1–6, zero for automatic).
- Without `--gate`, exit status is 0 even when findings or partial scans occur. With `--gate`, exit status is 1 when a new, unacknowledged `cannot_fail` finding from a rule with `gate: true` is present, 2 when a named path was not analyzed, and 0 otherwise. Fatal requests exit 2. Check stderr and the [JSON run summary](internal/engine/report.go) for warnings, unresolved tests and truncation, and see [docs/ci.md](docs/ci.md) for the pipeline contract, `--acknowledged` suppression, and reference workflows. Use [diagnostics](docs/diagnostics.md) to locate gaps even in quiet tests.

## Write a detector

A rule selects a graph object and states the claim, risk and suggested improvement. Named predicates compose typed relationships and can call other predicates. Adapters only translate language and framework semantics. All rules and predicates use the same language in YAML or JSON.

Inspect the catalog with `thinmint rules` and `thinmint predicates`. Inspect extracted entities and facts for a declaration with `thinmint facts PATH::TEST` (filter with `--entity` or `--fact`) or compare two declarations with `thinmint facts --diff PATH::TEST_A PATH::TEST_B`. Use `thinmint rules validate examples/early-return` from this checkout, then pass the bundle's absolute path to `--rules-file` when scanning.

The [mixed-format example](examples/early-return) finds an early return that can skip checks on individual items. Explicit bundles replace the bundled rules and retain the predicate library. thinmint never discovers policy from a scanned checkout.

Start with the [authoring guide](docs/authoring.md) and [analysis guide](docs/analysis.md). Go and Python are currently supported; use `thinmint languages` to check surface status and `thinmint frameworks` to inspect [framework conventions](docs/frameworks.md).

## Develop

Check formatting with `gofmt -l .`, then run `go vet ./...`, `go build ./...` and `go test -race ./...` as in [CI](.github/workflows/ci.yml). When the registry changes, regenerate the [schema](docs/thinmint.rules.schema.json) and [operator reference](docs/operators.md) with `go run . rules schema` and `go run . rules reference` (or `thinmint rules reference --by question` / `--by entity`).

Use inert examples where one semantic change distinguishes a weak check from a useful one.

## License and contributions

thinmint is licensed under the [Apache License, Version 2.0](LICENSE).
Contributors must [sign off their commits](CONTRIBUTING.md) under the Developer Certificate of Origin.
