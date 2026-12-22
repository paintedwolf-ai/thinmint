# Reading set

Changes to rules, adapters, and the engine are checked by reading findings on a
fixed set of public repositories. Nothing in a scanned checkout is ever built,
installed, executed, or modified.

## Pinned repositories

| Surface | Repository | URL | Revision | Frameworks |
|---|---|---|---|---|
| `go` | `spf13/cobra` | https://github.com/spf13/cobra.git | `27be41434d8149d6d08273b751ec070ad9bf6479` | `go-testing` |
| `go` | `stretchr/testify` | https://github.com/stretchr/testify.git | `87a7b9d57689f6579db2da795ab8deeab29cb724` | `go-testing`, `testify`, `testify-suite` |
| `py` | `python-jsonschema/jsonschema` | https://github.com/python-jsonschema/jsonschema.git | `d193205d6f28d99c0a2ed7a348466224b46877b6` | `unittest`, `pytest` |
| `py` | `numpy/numpy` | https://github.com/numpy/numpy.git | `62ea58f14db96ebf62cf1579c66edba67fbb861c` | `pytest`, `numpy-testing`, `unittest-mock` |
| `js` | `fastify/fast-uri` | https://github.com/fastify/fast-uri.git | `e1f3ccc565fa590e2a17b16468d8a22326841590` | `tape`, `node-assert` |
| `js` | `olivernn/lunr.js` | https://github.com/olivernn/lunr.js.git | `aa5a878f62a6bba1e8e5b95714899e17e8150b38` | `chai-assert`, `chai-expect` |
| `ts` | `colinhacks/zod` | https://github.com/colinhacks/zod.git | `e3309646b9165cffa3e0af305d9c01f6167bc2da` | `expect`, `expect-type` |
| `ts` | `mswjs/msw` | https://github.com/mswjs/msw.git | `82d330fda6e5187f6a8f0cab20c4dc65236151fd` | `expect`, `web-runners` |
| `tsx` | `pmndrs/jotai` | https://github.com/pmndrs/jotai.git | `cee57633e01e301cf5a60226f073f9de37544d39` | `expect`, `testing-library` |
| `tsx` | `TanStack/query` | https://github.com/TanStack/query.git | `6a85e7fcc91f1502a9180b47033bab60c2cc4559` | `expect`, `testing-library` |
| `rs` | `serde-rs/json` | https://github.com/serde-rs/json.git | `fb0e0849a5f39efdf2847519d762fd130ec9f290` | `rust-test` |
| `rs` | `chronotope/chrono` | https://github.com/chronotope/chrono.git | `e7742ad343abc486d11655b2b8e1a6520e6e82ec` | `rust-test` |
| `java` | `google/gson` | https://github.com/google/gson.git | `e44a74aa314719656369f5f6773fe0d358f8a8cd` | `junit4`, `junit5` |
| `java` | `junit-team/junit-framework` | https://github.com/junit-team/junit-framework.git | `fcac4a86dcb1e542f642f292eedb31e1452de353` | `junit5`, `assertj`, `mockito` |
| `kt` | `lysine-dev/okio` | https://github.com/lysine-dev/okio.git | `25ed276af42dc235a74f68b9bf1b2ab65f5519e7` | `kotlin-test`, `junit5` |
| `kt` | `InsertKoinIO/koin` | https://github.com/InsertKoinIO/koin.git | `3f7ae497c8c614ea6ab57e2d10f03230b27351dc` | `kotlin-test`, `junit4`, `junit5` |
| `cs` | `App-vNext/Polly` | https://github.com/App-vNext/Polly.git | `f12ab7bf765122f3e4be0e85c57f251b6cc64ee4` | `xunit`, `shouldly`, `moq` |
| `cs` | `serilog/serilog` | https://github.com/serilog/serilog.git | `09cc8b7a086d53e0bf71dadabdea8c4fddcd3b67` | `xunit`, `nunit` |
| `rb` | `rack/rack` | https://github.com/rack/rack.git | `11a10ea694235e387bbb95e0c2b593eda0166083` | `minitest`, `minitest-spec` |
| `rb` | `ruby-grape/grape` | https://github.com/ruby-grape/grape.git | `ceafd583201503678b09012226a96b4b4b33f3ea` | `rspec` |
| `php` | `guzzle/guzzle` | https://github.com/guzzle/guzzle.git | `5335371468236d720111906179d3c8e5d4dfad36` | `phpunit` |
| `php` | `pestphp/pest` | https://github.com/pestphp/pest.git | `e662d4478b29dda7f7f64743a40c56e98d6ce0b8` | `pest`, `phpunit` |
| `swift` | `apple/swift-argument-parser` | https://github.com/apple/swift-argument-parser.git | `56a2bc5f22e05cce8d3dfddda6112bd7aca01141` | `xctest`, `swift-testing` |
| `swift` | `apple/swift-algorithms` | https://github.com/apple/swift-algorithms.git | `c7ad20f895b0b5548a79cb80013dfb669de8a40f` | `xctest` |
| `cpp` | `fmtlib/fmt` | https://github.com/fmtlib/fmt.git | `2fc1b791713ef2f933afae35870577581f3e008d` | `gtest`, `gmock` |
| `cpp` | `catchorg/Catch2` | https://github.com/catchorg/Catch2.git | `d516f21139b479f28b4feb20829e8bb77c602bda` | `catch2` |

## Reading procedure

1. Run `thinmint scan --format json` on each pinned checkout without building,
   installing dependencies, or running its test suite.
2. For each rule and surface with added, lost, or changed findings, take every
   *N*th finding in report order (choose *N* to read up to 40 per rule and
   surface, with *N* = 1 when there are 40 or fewer).
3. Open the test declaration and decisive spans and mark each sampled finding:
   - **real gap**: the test genuinely passes for the faulty behavior shown,
   - **intended test**: the test intentionally checks only what it states, or
     the finding is a false positive,
   - **undecided**: the test's intent or context is unclear from the source.
4. Record *N*, the total findings per 100 tests, and the counts of real gaps,
   intended tests, and undecided cases. A reading is triage, never a label or a
   fixture. If a rule reads as mostly intended tests, narrow or remove it rather
   than lowering its priority.

## Comparing two builds

Write one JSON report per build from the repository root, then run
`go run ./internal/parity/cmd/parity --repo NAME BEFORE AFTER`.

| Result | Exit | Meaning |
|---|---|---|
| complete parity | 0 | Two unfiltered whole-repository reports from the same source, catalog, rule pack and framework tables agree, without warnings or truncation. |
| partial parity | 0 | The reports agree within the listed limitations, such as the same paths or base on both sides, another catalog, rule pack or framework digest, acknowledgements, warnings or truncation. |
| diff | 1 | Findings, counts or resolution differ. |
| incomplete | 2 | A display filter or `--limit` hid findings, the selections differ, or the candidate scan degraded. |

A report that lacks a field every scan writes is rejected with exit 2. Both
reports must come from builds that record `run.request`.
