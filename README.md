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

thinmint uses [gotreesitter](https://github.com/odvcencio/gotreesitter) to parse your code, follows values into assertions and traces paths that can skip them. For other checks, it can try a concrete [counterexample](docs/substitutions.md) against every modeled constraint on the result. It reports the example only when all those checks accept it.

Run `thinmint scan` locally or `thinmint scan --changed HEAD` to review your changes. In Git, thinmint reads working copies of tracked files, including staged additions. Use `git add` to include a new file. Analysis is read-only. It never runs your project, installs dependencies or asks an AI to judge your tests.

## How it works

- **Semantic analysis** — Identifies what assertions and operations mean.
- **Data-flow analysis** — Tracks values, dependencies and aliases.
- **Control-flow analysis** — Determines which execution paths can bypass checks.
- **Constraint analysis** — Determines what conditions a result must satisfy.
- **Counterexample generation** — Constructs alternative results and verifies them against modeled constraints.

## Install

Build from a thinmint checkout with [Go 1.26.12 or newer](go.mod). The binary includes the parser and all six grammar tables.

```sh
CGO_ENABLED=0 go build -o thinmint .
```

Put the binary on your PATH. Run `thinmint version` to check the build, bundled catalog, parser version and grammar sources before switching to the project you want to review.

## Run locally

Run `thinmint scan` from the root of a Git project. From a subdirectory it reports that directory. Finding IDs and paths are relative to the repository root in both cases. Start with `thinmint scan --limit 20` for a short review or `thinmint scan --changed HEAD` for local changes. Use `thinmint scan --help` for all options. Choose a report with `--format`: `text`, `json`, `sarif` or `markdown`.

Bundled rules are advisory, even with `--gate`. To block on findings, supply a trusted policy with `--rules-file` and mark the relevant rules with `gate: true`. Priority suggests what to read first. Check the evidence against the intended behavior. A quiet result offers no assurance of correctness.

Text [groups repeated evidence](docs/analysis.md#repeated-evidence). For an individual proof, pass the ID next to a finding (or `groups[].findings[].id` in JSON) to `thinmint explain FINDING_ID` with the same checkout, policy and revision options, or run `thinmint explain --rule RULE PATH::TEST` to see why a test-scoped rule matched or withheld. Put flags before positional arguments. An ID lookup searches the whole repository unless you add paths after the ID. The `--rule` form takes exactly one declaration and supports text or JSON.

### Practical scope

- Put paths after flags to restrict reported declarations. A subtest registered through a helper belongs to its calling test. thinmint still reads support definitions. It reads tracked working files, including staged additions, subject to [directory and file exclusions](docs/analysis.md#paths). A named path that cannot be analyzed is listed on stderr with the reason. Use a stable checkout.
- Add `--direct` to a comparison for added and modified declarations only.
- Filter by minimum group priority with `--severity medium` or select individual rules with repeated `--rule` flags.
- Set parser concurrency with `--workers` (1–6, zero for automatic).
- Findings affect exit status only with `--gate`. Exit 1 requires an unacknowledged, assumption-free `cannot_fail` finding on a complete declaration from an opted-in rule. With `--changed`, it must also be proven new. An unanalyzed named target can still cause exit 2 with `--gate`, even with bundled rules. Request and scanner errors can cause exit 2 in either mode. See the [CI contract](docs/ci.md) for precedence and examples.
- Check stderr and the [JSON run summary](internal/engine/report.go) for warnings, unresolved tests and truncation. Use [diagnostics](docs/diagnostics.md) to locate gaps even in quiet tests.

## Write a detector

A rule selects a graph object and states the claim, risk and suggested improvement. Named predicates compose typed relationships and can call other predicates. Adapters only translate language and framework semantics. All rules and predicates use the same language in YAML or JSON.

Inspect the catalog with `thinmint rules` and `thinmint predicates`. Inspect extracted entities and facts for a declaration with `thinmint facts PATH::TEST` (filter with `--entity Check`, `--fact check_kind` or both). Use `thinmint rules validate examples/early-return` from this checkout, then pass the bundle's absolute path to `--rules-file` when scanning.

Use the test label from the scan, including a suffix such as ` #2` for a repeated title. If several declarations have the same label in one file, inspection rejects the ambiguous selection.

To compare a positive case with a control, run `thinmint facts --diff --fact check_kind PATH::TEST_A PATH::TEST_B`. Each row groups observations by entity kind, fact, choice and truth. Read subjects and relation arguments on each side against that declaration's own `thinmint facts` output. Equal counts or labels such as `Check#0` do not establish correspondence. An empty list means no observation in that group. False and unknown have separate rows. Warnings identify which side reached the limit of 256 combinations per subject and relational fact. Use `--format json` for structured references.

The [mixed-format example](examples/early-return) finds an early return that can skip checks on individual items. Explicit bundles replace the bundled rules and retain the predicate library. thinmint never discovers policy from a scanned checkout.

Start with the [authoring guide](docs/authoring.md) and [analysis guide](docs/analysis.md). Use `thinmint languages` to check rule coverage on Go, Python, JavaScript, TypeScript, TSX and Rust. Use `thinmint frameworks` to inspect [framework conventions](docs/frameworks.md).

## Develop

Run `./task verify` from the checkout with a POSIX shell and Go. It checks formatting without writing, vets and builds all packages, then runs uncached tests without cgo and again with the race detector. Only the race detector needs cgo and a C compiler. [CI](.github/workflows/ci.yml) runs these steps individually and checks generated files, structural budgets and bundled examples.

Run an individual step with `./task fmt:check`, `./task vet`, `./task build`, `./task test` or `./task test:race`. Pass scoped Go test arguments after `--`.

```sh
./task test -- ./test/invariants/...
./task test:race -- ./internal/graph/lower -run '^TestRangeViewStorage$'
```

See [Contributing](CONTRIBUTING.md#shared-runners) for scheduler setup on shared runners.

When updating the parser or grammar sources, follow the [grammar regeneration instructions](internal/syntax/grammars/README.md).

CI compares the generated rule documentation byte for byte. Update the [schema](docs/thinmint.rules.schema.json) from `go run . rules schema` and the [operator reference](docs/operators.md) from `go run . rules reference`. Keep the default entity order for the checked-in reference. Use `thinmint rules reference --by question` to browse by question.

When language or rule support changes, replace the table block between the generation markers in [Supported surfaces](docs/analysis.md#supported-surfaces) with the output of `thinmint languages --format markdown`.

Use inert examples where one semantic change distinguishes a weak check from a useful one.

## License and contributions

thinmint is licensed under the [Apache License, Version 2.0](LICENSE).
Contributors must [sign off their commits](CONTRIBUTING.md) under the Developer Certificate of Origin.
