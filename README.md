# thinmint

*No relation to the cookie*

thinmint finds tests that can pass for the wrong reason. It parses tracked source with Tree-sitter, follows values into checks and looks for specific ways a defect could escape detection. It can also compare the working tree with a Git revision. It never runs the project, installs its dependencies or asks a model for a verdict.

A test that checks every search hit can pass when the search returns nothing. thinmint looks for a successful path with zero iterations and a check that depends on the loop element. If a match is required, check for the expected record. If no match is expected, check that the result is empty.

Even when the loop runs, a size check alone can accept the same one-item result for every input. [Loop replay](docs/substitutions.md#one-answer-across-iterations) looks for a common answer and reports when other tests require different answers.

## Install

The [release workflow](.github/workflows/release.yml) builds Linux and macOS binaries for amd64 and arm64. Verify the download against `SHA256SUMS` before making it executable.

For a tagged version, replace `VERSION` in `go install github.com/paintedwolf-ai/thinmint@VERSION`. Source builds require [Go 1.23 or newer](go.mod), CGO enabled and a C compiler for the Tree-sitter grammars. Run `go build -o thinmint .` from this checkout and put the binary on your PATH. Use `thinmint version` to identify the build, bundled catalog and grammars.

## Run locally

Run `thinmint scan` from the root of a Git project. Start with `thinmint scan --limit 20` for a short review or `thinmint scan --changed HEAD` for local changes. Use `thinmint scan --help` for all options. Choose a report with `--format`, including JSON, JSONL, SARIF and offline HTML.

Bundled rules report observations pending independent evaluation. Priority suggests what to read first. Check the evidence against the intended behavior. A quiet result offers no assurance of correctness.

Text and HTML [group repeated evidence](docs/analysis.md#repeated-evidence). For an individual proof, use `thinmint explain FINDING_ID` with the same checkout, policy and revision options. Put flags before positional arguments. Redacted IDs are local to one report.

### Practical scope

- Put paths after flags to restrict reported declarations. thinmint still reads support definitions. By default it reads tracked working files, including staged additions, subject to [directory and file exclusions](internal/engine/repository.go). Use a stable checkout.
- Add `--direct` to a comparison for added and modified declarations only. Combine `--at REV` with `--changed BASE` to [compare two commits](docs/analysis.md#revision-selection) without checking them out.
- Filter by minimum group priority with `--severity medium` or select individual rules with repeated `--rule` flags.
- Keep reports private. `--redact` hides source payloads and replaces names and paths with local tokens. Positions and rule IDs remain visible.
- Exit status 0 includes findings and partial scans. Fatal requests exit 2. Check stderr and the [JSON run summary](internal/engine/report.go) for warnings, unresolved tests and truncation. Use [diagnostics](docs/diagnostics.md) to locate gaps even in quiet tests, or [inventory](docs/evaluation.md) for local studies.

## Write a detector

A rule selects a graph object and states the claim, risk and suggested improvement. Named predicates compose typed relationships and can call other predicates. Adapters only translate language and framework semantics. All rules and predicates use the same language in YAML or JSON.

Inspect the catalog with `thinmint rules` and `thinmint predicates`. Use `thinmint rules validate examples/early-return` from this checkout, then pass the bundle's absolute path to `--rules-file` when scanning.

The [mixed-format example](examples/early-return) finds an early return that can skip checks on individual items. Explicit bundles replace the bundled rules and retain the predicate library. thinmint never discovers policy from a scanned checkout.

Start with the [authoring guide](docs/authoring.md) and [analysis guide](docs/analysis.md). Use `thinmint languages` to check adapter support and `thinmint frameworks` to inspect [framework conventions](docs/frameworks.md). Optional [compiler bindings](docs/resolution.md) can resolve additional calls. The TypeScript option runs external code and requires trusted tools outside the scanned checkout.

## Develop

Check formatting with `gofmt -l .`, then run `go vet ./...`, `go build ./...` and `go test -race ./...` as in [CI](.github/workflows/ci.yml). When the registry changes, regenerate the [schema](docs/thinmint.rules.schema.json) and [operator reference](docs/operators.md) with `go run . rules schema` and `go run . rules reference`.

Use inert examples where one semantic change distinguishes a weak check from a useful one. Measure detector changes on pinned open-source repositories with [strengthened-test pairs](docs/evaluation.md#strengthened-test-pairs), and review candidates and quiet cases there.

## License and contributions

thinmint is licensed under the [Apache License, Version 2.0](LICENSE).
Contributors must [sign off their commits](CONTRIBUTING.md) under the Developer Certificate of Origin.
