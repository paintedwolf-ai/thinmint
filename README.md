# thinmint

*No relation to the cookie*

thinmint finds tests that can pass for the wrong reason. It parses tracked source with Tree-sitter, follows values into checks and looks for specific ways a defect could escape detection. It can also compare the working tree with a Git revision. It never runs the project, installs its dependencies or asks a model for a verdict.

For example, every assertion here can be skipped when the search returns no results.

```python
def test_search():
    for hit in search("wolf"):
        assert "wolf" in hit.title
```

thinmint looks for a successful path with zero iterations and a check that depends on the loop element. If the fixture guarantees a match, assert that the expected record is present as well. For a search that should be empty, assert the empty result directly.

A second question is whether every iteration can accept the same answer. When a loop checks only that a result has one item, returning the same singleton for every input satisfies that check. [Loop replay](docs/substitutions.md#one-answer-across-iterations) looks for an example and reports when other tests require different answers.

## Install

The Tree-sitter grammars are C, so building thinmint requires CGO and a C compiler. With Go 1.23 or newer, install a tagged version.

```sh
CGO_ENABLED=1 go install github.com/paintedwolf-ai/thinmint@VERSION
```

Each release also carries binaries for Linux and macOS on amd64 and arm64 and a `SHA256SUMS` file. Windows is not built. Check a download before running it. On macOS, use `shasum -a 256` in place of `sha256sum`.

```sh
sha256sum --ignore-missing -c SHA256SUMS
chmod +x thinmint-linux-amd64
```

`thinmint version` prints the module version, the source revision, the bundled catalog digest that JSON reports as `run.catalog_digest` and each grammar module version. Unavailable values print as `unknown`.

## Run locally

Build with Go 1.23 or newer, CGO, a C compiler and Git. Run these commands from thinmint's checkout.

```sh
go build -o thinmint .
THINMINT="$PWD/thinmint"
```

From the root of a Git project, run the following commands.

```sh
"$THINMINT" scan --limit 20
"$THINMINT" scan --changed HEAD
"$THINMINT" scan --changed HEAD --direct
"$THINMINT" scan --rule T621 --rule T310
(umask 077 && "$THINMINT" scan --format html > "$HOME/thinmint-review.html")
```

All bundled rules are observations pending independent human evaluation, and plain `scan` prints them with an observation label. High, medium and low are proposed review priorities. A finding is a reason to read the test and its implementation. A quiet result offers no assurance of correctness.

Text and HTML group repeated evidence on one binding. Machine output preserves individual findings. See [review grouping](docs/analysis.md#repeated-evidence) and [diagnostic stages](docs/diagnostics.md#reading-the-stage-breakdown).

Use `thinmint explain FINDING_ID` with the same checkout, policy and revision options to inspect a finding. Place options before positional arguments. For example, use `thinmint explain --changed HEAD FINDING_ID` for a comparison. IDs incorporate the policy digest. Redacted IDs are local to one report.

### Practical scope

- Use `--severity medium` to show medium and high groups, `--limit N` to limit whole groups, and `--workers 1` through `--workers 6` to set concurrency. Supply paths after the flags to restrict reported declarations. The analyzer still reads support definitions.
- `--at REV` scans the committed blobs of a commit instead of the working tree. Combine it with `--changed BASE` to compare two commits without a checkout. See [revision selection](docs/analysis.md#revision-selection).
- `--changed REV` reads committed blobs without checking them out. It labels each group with the [reason for review](docs/analysis.md#revision-selection). Add `--direct` to see only added and modified declarations. It pairs unique declarations by path and name or an unambiguous whole-file move. Added and ambiguous declarations cannot establish a weakening. A deleted test has no current declaration to report.
- `--frameworks-file PATH` adds [framework tables](docs/frameworks.md) from a trusted path, for example to declare a project's own assertion helpers. `thinmint frameworks` lists the loaded tables, and `thinmint languages` prints each registered surface, its extensions, its bound frameworks and its capability matrix.
- Use [diagnostics](docs/diagnostics.md) to group unresolved analysis by language, framework and cause and locate affected declarations, including quiet tests.
- Output formats are `text`, `json`, `jsonl`, `html`, `sarif`, `diagnostics` and `inventory`. JSONL starts with a run record. Inventory emits one record per selected declaration for [local evaluation](docs/evaluation.md). Keep reports private. `--redact` removes source payloads and replaces names and paths with run-local tokens. Rule IDs and positions remain visible.
- Exit status 0 includes findings and partial scans. Fatal requests exit 2. Read the counts on stderr and inspect JSON `run.warnings`, `run.complete`, `run.unknowns`, `run.unknown_relations` and individual limitations. Missing information can suppress a finding.
- Without `--at`, thinmint reads tracked working files, including staged additions. It skips untracked files, vendor, third_party, node_modules, testdata, target and .venv directories. Nonregular entries, parse loss and source files over 4 MiB generate warnings. Use a stable checkout.

## Write a detector

A rule selects a graph object and states the claim, risk and suggested improvement. Named predicates compose typed relationships and can call other predicates. Adapters only translate language and framework semantics. All rules and predicates use the same language in YAML or JSON.

```sh
./thinmint rules
./thinmint rules show T621
./thinmint predicates show loop.checks_element
./thinmint rules validate examples/early-return
BUNDLE="$PWD/examples/early-return"
# In the target checkout
"$THINMINT" scan --rules-file "$BUNDLE"
```

The [mixed-format example](examples/early-return) finds an early return that can skip checks on individual items. Explicit bundles replace the bundled rules and retain the predicate library. thinmint never discovers policy from a scanned checkout.

Explore [operation observations](docs/operation-observations.md), [assertion slices](docs/slices.md), [mirrored calculations and stubs](docs/mirrors.md), and [equivalent cases and empty inputs](docs/domains.md).

thinmint can follow [summarized functions](docs/summaries.md) and [try replacement answers](docs/substitutions.md) against multiple checks or cases. A [custom rule](docs/counterexamples.md) can combine several candidate answers for one result. For example, a length check can admit a sequence containing two copies of the first item.

thinmint also follows [tracked text through helpers](docs/source.md) and identifies [circular registry checks](docs/circular.md). [Observation groups](docs/observations.md) isolate the checks on each output, so a strong check of one serialization can coexist with a weak check of another.

For optional [compiler-assisted bindings](docs/resolution.md), add `--compiler` for Go or `--typescript /absolute/trusted/typescript/lib/typescript.js` for JavaScript and TypeScript. The latter executes an external compiler using Node. Supply trusted tools outside the scanned checkout. Use matching options for scans and explanations.

Read the [authoring guide](docs/authoring.md), [operator reference](docs/operators.md), [schema](docs/thinmint.rules.schema.json) and [language support and limits](docs/analysis.md).

## Develop

```sh
go test -race ./...
go vet ./...
go build ./...
gofmt -l .
```

Regenerate the [schema](docs/thinmint.rules.schema.json) and [operator reference](docs/operators.md) with `go run . rules schema` and `go run . rules reference` when the registry changes. The `CI` workflow runs these checks on every pull request, drafts included, on Linux and macOS.

Use inert examples where one semantic change distinguishes a weak check from a useful one. Measure detector changes on pinned open-source repositories with [strengthened-test pairs](docs/evaluation.md#strengthened-test-pairs), and review candidates and quiet cases there. thinmint is an advisory utility. It never installs a gate in a scanned project, and its own workflow never scans another repository or uploads a report.

## License and contributions

thinmint is licensed under the [Apache License, Version 2.0](LICENSE).
Contributors must [sign off their commits](CONTRIBUTING.md) under the Developer Certificate of Origin.
