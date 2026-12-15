# Thin

Thin finds tests that can pass for the wrong reason. It parses tracked source with Tree-sitter, follows values into checks and looks for specific ways a defect could escape detection. It can also compare the working tree with a Git revision. It never runs the project, installs its dependencies or asks a model for a verdict.

For example, every assertion here can be skipped when the search returns no results.

```python
def test_search():
    for hit in search("wolf"):
        assert "wolf" in hit.title
```

Thin looks for a successful path with zero iterations and a check that depends on the loop element. If the fixture guarantees a match, assert that the expected record is present as well. For a search that should be empty, assert the empty result directly.

## Run locally

Build with Go 1.23 or newer, CGO, a C compiler and Git. Run these commands from Thin's checkout.

```sh
go build -o thin .
THIN="$PWD/thin"
```

From the root of a Git project, run the following commands.

```sh
"$THIN" scan --all --limit 20
"$THIN" scan --all --changed HEAD
"$THIN" scan --rule T621 --rule T310
(umask 077 && "$THIN" scan --all --format html > "$HOME/thin-review.html")
```

**Use `--all` on this build.** All 75 bundled rules are observations pending independent human evaluation. Plain `scan` hides observations. Selecting a rule explicitly includes its observations. High, medium and low are proposed review priorities. A finding is a reason to read the test and its implementation. A quiet result offers no assurance of correctness.

The optional [contract audit](docs/counterexamples.md#targeted-contract-audit) asks broader questions about failure causes, payload identity and empty results. These checks often flag intentional contracts. Run them separately with `thin scan --all --rules-file /path/to/thin/examples/contract-audit` on a checkout of the target.

Use `thin explain FINDING_ID` with the same checkout, policy and revision options to inspect a finding. Place options before positional arguments. For example, use `thin explain --changed HEAD FINDING_ID` for a comparison. IDs incorporate the policy digest. Redacted IDs are local to one report.

### Practical scope

- Use `--severity medium` to show medium and high groups, `--limit N` to limit whole groups, and `--workers 1` through `--workers 6` to set concurrency. Supply paths after the flags to restrict reported declarations. The analyzer still reads support definitions.
- `--changed REV` reads committed blobs without checking them out. It includes modified test files and recognized changes in dependencies. It pairs unique declarations by path and name or an unambiguous whole-file move. Added and ambiguous declarations cannot establish a weakening. A deleted test has no current declaration to report.
- Use [diagnostics](docs/diagnostics.md) to group unresolved analysis by language, framework and cause and locate affected declarations, including quiet tests.
- Output formats are `text`, `json`, `jsonl`, `html`, `sarif`, `diagnostics` and `inventory`. JSONL starts with a run record. Inventory emits one record per selected declaration for [local evaluation](docs/evaluation.md). Keep reports private. `--redact` removes source payloads and replaces names and paths with run-local tokens. Rule IDs and positions remain visible.
- Exit status 0 includes findings and partial scans. Fatal requests exit 2. Read the counts on stderr and inspect JSON `run.warnings`, `run.complete`, `run.unknown_relations` and individual limitations. Missing information can suppress a finding.
- Thin reads tracked working files, including staged additions. It skips untracked files, vendor, third_party, node_modules, testdata, target and .venv directories. Nonregular entries, parse loss and source files over 4 MiB generate warnings. Use a stable checkout.

## Write a detector

A rule selects a graph object and states the claim, risk and suggested improvement. Named predicates compose typed relationships and can call other predicates. Adapters only translate language and framework semantics. All rules and predicates use the same language in YAML or JSON.

```sh
./thin rules
./thin rules show T621
./thin predicates show loop.checks_element
./thin rules validate examples/early-return
BUNDLE="$PWD/examples/early-return"
# In the target checkout
"$THIN" scan --all --rules-file "$BUNDLE"
```

The [mixed-format example](examples/early-return) finds an early return that can skip checks on individual items. Explicit bundles replace the bundled rules and retain the predicate library. Thin never discovers policy from a scanned checkout.

Explore [assertion slices](docs/slices.md), [mirrored calculations and stubs](docs/mirrors.md), and [equivalent cases and empty inputs](docs/domains.md).

Thin can follow [summarized functions](docs/summaries.md) and [try replacement answers](docs/substitutions.md) against multiple checks or cases. A [custom rule](docs/counterexamples.md) can combine several candidate answers for one result. For example, Thin can show a single error message that passes a table of different invalid inputs.

Thin also follows [tracked text through helpers](docs/source.md), identifies [circular registry checks](docs/circular.md), and compares [competing implementations](docs/alternatives.md). [Observation groups](docs/observations.md) isolate the checks on each output, so a strong check of one serialization can coexist with a weak check of another.

For optional [compiler-assisted bindings](docs/resolution.md), add `--compiler` for Go or `--typescript /absolute/trusted/typescript/lib/typescript.js` for JavaScript and TypeScript. The latter executes an external compiler using Node. Supply trusted tools outside the scanned checkout. Use matching options for scans and explanations.

Read the [authoring guide](docs/authoring.md), [operator reference](docs/operators.md), [schema](docs/thin.rules.schema.json) and [language support and limits](docs/analysis.md).

## Develop

```sh
go test -race ./...
go vet ./...
go build ./...
```

Use inert examples where one semantic change distinguishes a weak check from a useful one. Review candidates and quiet cases on a separate local corpus. Thin is an advisory utility and does not install a CI gate.
