# Reading set

Changes to rules, adapters, and the engine are checked by reading findings on a
fixed set of public repositories. Nothing in a scanned checkout is ever built,
installed, executed, or modified.

## Pinned repositories

87 public projects: 59 to work with and 28 held back. The number of test files
is counted by path, without vendored folders. For Rust it is the number of
files with a test attribute. Stars and downloads are from 22 December 2026
(GitHub, packages.ecosyste.ms).

### Working part

An everyday comparison uses a few projects of the surfaces that changed. The
whole working part is for changes to rules and before a release.

| Surface | Repository | Revision | Kind | Stars and use | Test files |
|---|---|---|---|---|---:|
| `go` | [`spf13/cobra`](https://github.com/spf13/cobra) | `27be41434d8149d6d08273b751ec070ad9bf6479` | library, command line | 45.0k | 17 |
| `go` | [`stretchr/testify`](https://github.com/stretchr/testify) | `87a7b9d57689f6579db2da795ab8deeab29cb724` | **test framework** | 26.3k | 21 |
| `go` | [`milvus-io/milvus`](https://github.com/milvus-io/milvus) | `ffef81a1b8d26c507c0ed88e257c77e9109ccf5d` | application, database | 46.9k | 2,944 |
| `go` | [`qax-os/excelize`](https://github.com/qax-os/excelize) | `30314067d6e36ecda003ab992557e300bc5d0f91` | library, office documents | 21.2k | 31 |
| `go` | [`github/github-mcp-server`](https://github.com/github/github-mcp-server) | `21add7044ed06c45fb9d78990b2ba4a840b109d5` | application, developer platform | 35.5k | 172 |
| `go` | [`d2lang/d2`](https://github.com/d2lang/d2) | `14c73e93c1f779d9fdecbc7b920b4415ff1256de` | application, diagrams | 26.3k | 1,415 |
| `go` | [`go-kratos/kratos`](https://github.com/go-kratos/kratos) | `56cfd65deee99fe63559d2f875ea6723191b1507` | framework, microservices | 26.1k | 127 |
| `py` | [`python-jsonschema/jsonschema`](https://github.com/python-jsonschema/jsonschema) | `d193205d6f28d99c0a2ed7a348466224b46877b6` | library, validation | 5.0k | 9 |
| `py` | [`numpy/numpy`](https://github.com/numpy/numpy) | `62ea58f14db96ebf62cf1579c66edba67fbb861c` | library, numerics | 33.8k | 184 |
| `py` | [`openai/openai-python`](https://github.com/openai/openai-python) | `755e79efbc8ca655c463292ddea9ddbbd22f20f0` | library, ai; 133 of the test files are generated | 32.5k; 410.4 million downloads a month | 371 |
| `py` | [`python-attrs/attrs`](https://github.com/python-attrs/attrs) | `48e79a8f89ca6b930b7b8524265d82613dfcabec` | library, data classes | 5.9k; 1.01 billion downloads a month | 26 |
| `py` | [`9001/copyparty`](https://github.com/9001/copyparty) | `c61965396b3f61c284fc90c49bd22672e2b91a00` | application, file server | 47.7k | 13 |
| `py` | [`Kludex/uvicorn`](https://github.com/Kludex/uvicorn) | `2a9369d442e16d565f51f70d3520dfd7cfcbc87b` | application, web server | 11.2k; 784.6 million downloads a month | 24 |
| `py` | [`openbq-org/OpenBB`](https://github.com/openbq-org/OpenBB) | `97d575ea360144bafb71e986040f27f9df5d6cef` | application, finance data | 76.8k | 878 |
| `py` | [`paperless-ngx/paperless-ngx`](https://github.com/paperless-ngx/paperless-ngx) | `af44a00277e43df512029852ea04cf02e1a59819` | application, document management | 49.6k | 193 |
| `js` | [`fastify/fast-uri`](https://github.com/fastify/fast-uri) | `e1f3ccc565fa590e2a17b16468d8a22326841590` | library, URLs | 136 | 32 |
| `js` | [`olivernn/lunr.js`](https://github.com/olivernn/lunr.js) | `aa5a878f62a6bba1e8e5b95714899e17e8150b38` | library, search; no push since 2024 | 9.2k | 21 |
| `js` | [`jprichardson/node-fs-extra`](https://github.com/jprichardson/node-fs-extra) | `55a555ff693105615155f4543646a6b121af1a07` | library, file systems | 9.6k; 1.39 billion downloads a month | 83 |
| `js` | [`GoogleChrome/lighthouse`](https://github.com/GoogleChrome/lighthouse) | `380abd70b6cd4719950e8c8ea8a561e05387c61a` | application, web performance | 31.4k | 447 |
| `ts` | [`colinhacks/zod`](https://github.com/colinhacks/zod) | `e3309646b9165cffa3e0af305d9c01f6167bc2da` | library, validation | 44.7k | 206 |
| `ts` | [`mswjs/msw`](https://github.com/mswjs/msw) | `82d330fda6e5187f6a8f0cab20c4dc65236151fd` | library, request mocking | 18.4k | 342 |
| `ts` | [`agalwood/Motrix`](https://github.com/agalwood/Motrix) | `3dbdaf6682f31cae462e3672053781586a1a3562` | application, download manager | 60.0k | 914 |
| `ts` | [`immutable-js/immutable-js`](https://github.com/immutable-js/immutable-js) | `46324736b59370ef77c235a89afa5daecf703c55` | library, data structures | 33.0k | 53 |
| `tsx` | [`pmndrs/jotai`](https://github.com/pmndrs/jotai) | `cee57633e01e301cf5a60226f073f9de37544d39` | library, state | 21.4k | 36 |
| `tsx` | [`TanStack/query`](https://github.com/TanStack/query) | `6a85e7fcc91f1502a9180b47033bab60c2cc4559` | library, data fetching | 50.8k | 160 |
| `tsx` | [`reactive-resume/reactive-resume`](https://github.com/reactive-resume/reactive-resume) | `0d44d18061487c6138e8aa2365212b64f58ab83c` | application, documents | 46.8k | 176 |
| `tsx` | [`meta/astryx`](https://github.com/meta/astryx) | `83ce3afc90af730349f73fd8ac9d7e23def3f68d` | library, user interface | 37.0k | 1,454 |
| `rs` | [`serde-rs/json`](https://github.com/serde-rs/json) | `fb0e0849a5f39efdf2847519d762fd130ec9f290` | library, serialization | 5.8k | 20 |
| `rs` | [`chronotope/chrono`](https://github.com/chronotope/chrono) | `e7742ad343abc486d11655b2b8e1a6520e6e82ec` | library, dates and times | 4.0k | 33 |
| `rs` | [`openai/codex`](https://github.com/openai/codex) | `eb8a1ed9c8a50a519e054ccc6f07c9e3f173be8d` | application, ai | 139.7k | 3,169 |
| `rs` | [`actix/actix-web`](https://github.com/actix/actix-web) | `1221c8e2fb9c4e19fdb80e9421817b9266604a79` | framework, web framework | 25.1k | 194 |
| `java` | [`google/gson`](https://github.com/google/gson) | `e44a74aa314719656369f5f6773fe0d358f8a8cd` | library, serialization | 24.2k | 147 |
| `java` | [`junit-team/junit-framework`](https://github.com/junit-team/junit-framework) | `fcac4a86dcb1e542f642f292eedb31e1452de353` | **test framework** | 7.1k | 869 |
| `java` | [`cabaletta/baritone`](https://github.com/cabaletta/baritone) | `5aaf8ead444a7a813774cd8a6495e8f200d1db12` | application, games | 9.4k | 23 |
| `java` | [`flowable/flowable-engine`](https://github.com/flowable/flowable-engine) | `872474f950b7892e23140bcf478603db41834aa3` | framework, workflow | 9.7k | 2,450 |
| `kt` | [`lysine-dev/okio`](https://github.com/lysine-dev/okio) | `25ed276af42dc235a74f68b9bf1b2ab65f5519e7` | library, input and output | 9.1k | 110 |
| `kt` | [`InsertKoinIO/koin`](https://github.com/InsertKoinIO/koin) | `3f7ae497c8c614ea6ab57e2d10f03230b27351dc` | framework, dependency injection | 10.0k | 151 |
| `kt` | [`meta/litho`](https://github.com/meta/litho) | `874232fc26d601697583b485704cbdc5560e243d` | framework, user interface | 7.8k | 733 |
| `kt` | [`shiaho777/web-to-app`](https://github.com/shiaho777/web-to-app) | `bec726d32407d4955f3e96174e50fcc736617ca8` | application, application builder | 7.7k | 546 |
| `cs` | [`App-vNext/Polly`](https://github.com/App-vNext/Polly) | `f12ab7bf765122f3e4be0e85c57f251b6cc64ee4` | library, resilience | 14.3k | 325 |
| `cs` | [`serilog/serilog`](https://github.com/serilog/serilog) | `09cc8b7a086d53e0bf71dadabdea8c4fddcd3b67` | library, logging | 8.1k | 328 |
| `cs` | [`peass-ng/PEASS-ng`](https://github.com/peass-ng/PEASS-ng) | `1fc8b8f8164370deef779753893c129f5458eac4` | application, security | 21.0k | 87 |
| `cs` | [`MonoGame/MonoGame`](https://github.com/MonoGame/MonoGame) | `d538d251b5f6965463ce9dc37abb425786fe198b` | framework, games | 14.7k | 213 |
| `rb` | [`rack/rack`](https://github.com/rack/rack) | `11a10ea694235e387bbb95e0c2b593eda0166083` | library, web server interface | 5.1k | 39 |
| `rb` | [`ruby-grape/grape`](https://github.com/ruby-grape/grape) | `ceafd583201503678b09012226a96b4b4b33f3ea` | framework, web APIs | 10.0k | 176 |
| `rb` | [`refinery/refinerycms`](https://github.com/refinery/refinerycms) | `7fadb8d42e9c562f22b320e96b98a45414d08898` | framework, content management | 3.9k | 76 |
| `rb` | [`Freika/dawarich`](https://github.com/Freika/dawarich) | `7b870e0019a8a91e03a5cc52225bfea1496abd30` | application, location history | 11.2k | 1,530 |
| `php` | [`guzzle/guzzle`](https://github.com/guzzle/guzzle) | `5335371468236d720111906179d3c8e5d4dfad36` | library, HTTP client | 23.4k | 74 |
| `php` | [`pestphp/pest`](https://github.com/pestphp/pest) | `e662d4478b29dda7f7f64743a40c56e98d6ce0b8` | **test framework** | 11.8k | 462 |
| `php` | [`MISP/MISP`](https://github.com/MISP/MISP) | `4fc693ef8be11e55b1b1023aafeb7c6efcfe5717` | application, security | 6.8k | 330 |
| `php` | [`hyperf/hyperf`](https://github.com/hyperf/hyperf) | `111f4122bbd2551726df980a01c040e88bdb4d09` | framework, microservices | 6.9k | 906 |
| `swift` | [`apple/swift-argument-parser`](https://github.com/apple/swift-argument-parser) | `56a2bc5f22e05cce8d3dfddda6112bd7aca01141` | library, command line | 3.8k | 65 |
| `swift` | [`apple/swift-algorithms`](https://github.com/apple/swift-algorithms) | `c7ad20f895b0b5548a79cb80013dfb669de8a40f` | library, algorithms | 6.3k | 28 |
| `swift` | [`ronitsingh10/FineTune`](https://github.com/ronitsingh10/FineTune) | `2285279d36d3f8115c1c2d4aecd904f1bdf96a51` | application, audio | 10.6k | 54 |
| `swift` | [`AppPear/ChartView`](https://github.com/AppPear/ChartView) | `df0b2641132b916fafe81b0c899014c01c7f98e8` | library, charts | 5.6k | 11 |
| `cpp` | [`fmtlib/fmt`](https://github.com/fmtlib/fmt) | `2fc1b791713ef2f933afae35870577581f3e008d` | library, text formatting | 26.0k | 44 |
| `cpp` | [`catchorg/Catch2`](https://github.com/catchorg/Catch2) | `d516f21139b479f28b4feb20829e8bb77c602bda` | **test framework** | 21.7k | 105 |
| `cpp` | [`x64dbg/x64dbg`](https://github.com/x64dbg/x64dbg) | `e77968e1d34efdda59ca50260a4d1dcfdfbca5fa` | application, debugger; 15 of the files hold tests, the others are programs that the tests debug | 50.7k | 74 |
| `cpp` | [`protocolbuffers/protobuf`](https://github.com/protocolbuffers/protobuf) | `cd71a7096f133c549fe9d1254c1e4e36020b2a54` | library, serialization | 72.3k | 243 |

### Held-back part

These projects show whether a change only fits the projects we already read.
Do not open their tests, count their frameworks or fix anything against them
before the final qualification. A project that has been read moves to the working part.

| Surface | Repository | Revision | Kind | Stars and use | Test files |
|---|---|---|---|---|---:|
| `go` | [`aquasecurity/trivy`](https://github.com/aquasecurity/trivy) | `a3fa59c31891884912704decc11aac0b09e19ab0` | application, security | 41.3k | 608 |
| `go` | [`knadh/listmonk`](https://github.com/knadh/listmonk) | `1c53af73702547ed11ece6f0fa71cc7aab85772d` | application, mail | 24.8k | 10 |
| `go` | [`prometheus/client_golang`](https://github.com/prometheus/client_golang) | `07a649b587de471c21cbd692ed2a9164a445ff9f` | library, monitoring | 6.1k; used by 220,775 repositories | 71 |
| `py` | [`D4Vinci/Scrapling`](https://github.com/D4Vinci/Scrapling) | `b6d1bb2bf6b545038210027e6ddc4731cf1d7e40` | library, web scraping | 110.3k | 99 |
| `py` | [`sqlmapproject/sqlmap`](https://github.com/sqlmapproject/sqlmap) | `3cbd8e2e1fffbe8f26142ead9257d368b184b76a` | application, security | 39.3k | 127 |
| `py` | [`blakeblackshear/frigate`](https://github.com/blakeblackshear/frigate) | `7e057958aea3de6ac31e6cc62614b21f51ceb12c` | application, video surveillance | 38.9k | 193 |
| `js` | [`bilawalsidhu/gods-eye-view`](https://github.com/bilawalsidhu/gods-eye-view) | `7a6d14fa9a8f6798fc89855b83ff3190011709d2` | application, maps | 70.0k | 2,006 |
| `js` | [`validatorjs/validator.js`](https://github.com/validatorjs/validator.js) | `9ff342479591ca5a43cb30000195bcf55c1bbed9` | library, validation | 23.7k | 15 |
| `ts` | [`upstash/context7`](https://github.com/upstash/context7) | `58bb4de44aec073579d43dbc54b71dc652155c15` | application, ai | 66.8k | 73 |
| `ts` | [`isaacs/minimatch`](https://github.com/isaacs/minimatch) | `124c4febe65d711938ba19196e93076a54c04ee6` | library, pattern matching | 3.5k; 4.30 billion downloads a month | 23 |
| `tsx` | [`OpenHands/OpenHands`](https://github.com/OpenHands/OpenHands) | `c49f1584b0b1f7a5f322ae3533e4d4a2e1ac6dc8` | application, ai | 96.1k | 518 |
| `tsx` | [`honojs/hono`](https://github.com/honojs/hono) | `602ee7762c7fe2e1152a64ab963fdd38f190c0a7` | framework, web framework | 33.6k | 26 |
| `rs` | [`dandavison/delta`](https://github.com/dandavison/delta) | `99fda3bb5bb3dd0e18e8fa0ccba32e25a7903f31` | application, developer tools | 33.1k | 67 |
| `rs` | [`rust-num/num-traits`](https://github.com/rust-num/num-traits) | `1166177ec398601d6dd4d88891cf7674f3978888` | library, numerics | 987; 1.43 billion downloads in total | 13 |
| `java` | [`binarywang/WxJava`](https://github.com/binarywang/WxJava) | `6a76e26430310406cd278469a818d53909489274` | library, client for a web API | 33.2k | 477 |
| `java` | [`termux/termux-app`](https://github.com/termux/termux-app) | `e61a5bec9cb0a4b69476c35d08381a3ab94c6c4d` | application, terminal | 67.7k | 23 |
| `kt` | [`Triple-T/gradle-play-publisher`](https://github.com/Triple-T/gradle-play-publisher) | `ee0870c35c788de6c5df75432f14bda29fdaa689` | library, build and release | 4.3k | 33 |
| `kt` | [`rikkahub/rikkahub`](https://github.com/rikkahub/rikkahub) | `3a6ee12246b531b998b0b21304251e0e7a51f821` | application, ai | 9.7k | 190 |
| `cs` | [`bchavez/Bogus`](https://github.com/bchavez/Bogus) | `6ece18c5c22648ab4606e45a0aaf2f07fc5259e4` | library, sample data | 9.8k | 112 |
| `cs` | [`MathewSachin/Captura`](https://github.com/MathewSachin/Captura) | `3fdf41529bf4d50cd7a85aedd856f30e34279a47` | application, screen capture | 10.9k | 12 |
| `rb` | [`ankane/searchkick`](https://github.com/ankane/searchkick) | `5d98e4867b3cf5fa5fe876454fb25496e4ef9719` | library, search | 6.7k | 46 |
| `rb` | [`github-changelog-generator/github-changelog-generator`](https://github.com/github-changelog-generator/github-changelog-generator) | `ea497d0e7ce14135769b74c18d7f9520be3d4844` | application, developer tools | 7.5k | 16 |
| `php` | [`matomo-org/matomo`](https://github.com/matomo-org/matomo) | `d9520763eb1431ce9c62cf65edefba97747db925` | application, web analytics | 22.1k | 1,275 |
| `php` | [`doctrine/collections`](https://github.com/doctrine/collections) | `3bfc8db0cde488306bad2619b09fcf5f6f9994c9` | library, data structures | 6.0k | 20 |
| `swift` | [`openclaw/Peekaboo`](https://github.com/openclaw/Peekaboo) | `899961646245bf2aeee195b040cc89f0f028fed1` | application, ai | 5.7k | 1,055 |
| `swift` | [`Cocoanetics/DTCoreText`](https://github.com/Cocoanetics/DTCoreText) | `81a4397356e44e5c26e7dd0d0b393b5efb0ea51c` | library, text rendering | 6.4k | 32 |
| `cpp` | [`sogou/workflow`](https://github.com/sogou/workflow) | `4f5abd5f244a36399d5ba260b8b67a0b05e062e0` | framework, networking | 14.4k | 13 |
| `cpp` | [`SunshineStream/Sunshine`](https://github.com/SunshineStream/Sunshine) | `63ef8c9f4de307356b39a5df3fe466fffc7e6d31` | application, game streaming | 45.3k | 83 |

### How they were chosen

The first two projects of each surface were here before. The other 61 were
drawn, and thinmint was not run on any candidate.

- Pool for each surface: the 200 GitHub projects with the most stars and the
  100 most used packages of the language's registry. Swift and C++ have no
  registry with usable numbers.
- The order in the pool is the sha256 of a fixed seed and the name. The first
  project that meets the conditions gets the place.
- Conditions: a commit in the last year, an open-source licence, 10 to 5,000
  test files, no fork, no copy, no list or course, no test framework, no suite
  that is mostly generated, and another owner and domain than those already
  chosen for the surface.
- Go and Python have five applications and three libraries or frameworks, every
  other surface two and two. Each has a small and a large suite.
- Python has one more place, for a web application built on Django or Flask.
  It was added after the draw, because the draw had none.
- A second hash of the name decides which third is held back.

### What the set does not show

- The pool is popular projects. Small, internal or little maintained code is
  missing, and stars also measure attention. AI tools fill much of the pools,
  so each surface has at most one of them among the drawn projects.
- A language has four to twelve working projects, so a framework that is absent
  here can still be common. Absence is no reason to drop support.
- Whether a project is an application, and its domain, was judged by hand from
  its description.
- Most large suites are applications of one company or team, so their habits
  weigh heavily in every count of files.

### Frameworks in the working part

Files that import a framework, found by text search, so the numbers are rough.
Listed from 10 files. Read the number of projects first: a framework that only
one project uses says little about how common it is. For example, all uses of
`mockey` are in milvus. Generated test files, among them 133 in openai-python,
are left out.

Frameworks used without an import are undercounted: Jest, Mocha and Vitest
globals, and C# namespaces that a project file imports for all files (xUnit,
Shouldly and NSubstitute in Polly).

| Language | Framework or helper | Projects | Files | Largest share |
|---|---|---:|---:|---|
| Go | testing | 7 of 7 | 4,606 | `milvus-io/milvus` 62% |
| Go | testify require | 5 of 7 | 2,259 | `milvus-io/milvus` 88% |
| Go | testify assert | 5 of 7 | 1,468 | `milvus-io/milvus` 82% |
| Go | httptest | 5 of 7 | 155 | `milvus-io/milvus` 61% |
| Go | testify mock | 3 of 7 | 579 | `milvus-io/milvus` 99% |
| Go | testify suite | 2 of 7 | 334 | `milvus-io/milvus` 100% |
| Go | testing/fstest, iotest | 2 of 7 | 60 | `d2lang/d2` 92% |
| Go | synctest | 2 of 7 | 53 | `milvus-io/milvus` 89% |
| Go | mockey (bytedance) | 1 of 7 | 737 | **only `milvus-io/milvus`** |
| Python | unittest.mock | 7 of 8 | 327 | `openbq-org/OpenBB` 60% |
| Python | pytest | 6 of 8 | 1,389 | `openbq-org/OpenBB` 57% |
| Python | monkeypatch | 6 of 8 | 635 | `openbq-org/OpenBB` 80% |
| Python | unittest | 6 of 8 | 42 | `9001/copyparty` 36% |
| Python | capsys / caplog | 5 of 8 | 102 | `openbq-org/OpenBB` 43% |
| Python | pytest-asyncio / anyio | 4 of 8 | 127 | `openbq-org/OpenBB` 59% |
| Python | hypothesis | 3 of 8 | 10 | `python-attrs/attrs` 70% |
| Python | pytest-mock (mocker) | 2 of 8 | 62 | `paperless-ngx/paperless-ngx` 97% |
| Python | freezegun / time-machine | 2 of 8 | 10 | `paperless-ngx/paperless-ngx` 60% |
| Python | numpy.testing | 1 of 8 | 147 | **only `numpy/numpy`** |
| Python | Django test | 1 of 8 | 65 | **only `paperless-ngx/paperless-ngx`** |
| Python | VCR / pytest-recorder | 1 of 8 | 21 | **only `openbq-org/OpenBB`** |
| Python | FastAPI/Starlette TestClient | 1 of 8 | 16 | **only `openbq-org/OpenBB`** |
| JavaScript, TypeScript | vitest | 6 of 12 | 2,199 | `meta/astryx` 41% |
| JavaScript, TypeScript | @testing-library | 5 of 12 | 1,004 | `meta/astryx` 79% |
| JavaScript, TypeScript | node:assert | 4 of 12 | 233 | `GoogleChrome/lighthouse` 64% |
| JavaScript, TypeScript | jest global (jest.fn, jest.mock, ...) | 3 of 12 | 343 | `meta/astryx` 96% |
| JavaScript, TypeScript | @playwright/test | 2 of 12 | 65 | `agalwood/Motrix` 83% |
| JavaScript, TypeScript | react-test-renderer | 1 of 12 | 484 | **only `meta/astryx`** |
| JavaScript, TypeScript | msw | 1 of 12 | 262 | **only `mswjs/msw`** |
| JavaScript, TypeScript | @jest/globals | 1 of 12 | 53 | **only `immutable-js/immutable-js`** |
| JavaScript, TypeScript | storybook test | 1 of 12 | 39 | **only `meta/astryx`** |
| JavaScript, TypeScript | puppeteer | 1 of 12 | 36 | **only `GoogleChrome/lighthouse`** |
| JavaScript, TypeScript | tape | 1 of 12 | 32 | **only `fastify/fast-uri`** |
| JavaScript, TypeScript | testdouble | 1 of 12 | 14 | **only `GoogleChrome/lighthouse`** |
| JavaScript, TypeScript | fast-check | 1 of 12 | 13 | **only `immutable-js/immutable-js`** |
| Rust | #[test] (std) | 4 of 4 | 1,956 | `openai/codex` 92% |
| Rust | tokio::test | 2 of 4 | 2,029 | `openai/codex` 94% |
| Rust | assert_matches | 2 of 4 | 81 | `openai/codex` 99% |
| Rust | pretty_assertions | 1 of 4 | 2,913 | **only `openai/codex`** |
| Rust | insta | 1 of 4 | 533 | **only `openai/codex`** |
| Rust | wiremock | 1 of 4 | 487 | **only `openai/codex`** |
| Rust | test-case | 1 of 4 | 480 | **only `openai/codex`** |
| Rust | predicates | 1 of 4 | 34 | **only `openai/codex`** |
| Rust | serial_test | 1 of 4 | 33 | **only `openai/codex`** |
| Rust | assert_cmd | 1 of 4 | 29 | **only `openai/codex`** |
| Java, Kotlin | JUnit 4 | 8 of 8 | 1,600 | `meta/litho` 43% |
| Java, Kotlin | JUnit 3 | 6 of 8 | 25 | `flowable/flowable-engine` 48% |
| Java, Kotlin | JUnit 5+ | 5 of 8 | 2,261 | `flowable/flowable-engine` 59% |
| Java, Kotlin | androidx.test / Espresso | 4 of 8 | 302 | `shiaho777/web-to-app` 50% |
| Java, Kotlin | Mockito | 4 of 8 | 182 | `junit-team/junit-framework` 52% |
| Java, Kotlin | AssertJ | 3 of 8 | 2,267 | `flowable/flowable-engine` 59% |
| Java, Kotlin | Robolectric | 3 of 8 | 669 | `meta/litho` 65% |
| Java, Kotlin | kotlin.test | 3 of 8 | 162 | `InsertKoinIO/koin` 59% |
| Java, Kotlin | coroutines-test | 3 of 8 | 36 | `shiaho777/web-to-app` 72% |
| Java, Kotlin | Hamcrest | 3 of 8 | 21 | `meta/litho` 62% |
| Java, Kotlin | Truth | 2 of 8 | 625 | `shiaho777/web-to-app` 78% |
| Java, Kotlin | Spring test | 1 of 8 | 180 | **only `flowable/flowable-engine`** |
| Java, Kotlin | mockito-kotlin | 1 of 8 | 76 | **only `meta/litho`** |
| Java, Kotlin | Awaitility | 1 of 8 | 13 | **only `flowable/flowable-engine`** |
| C# | xUnit | 2 of 4 | 109 | `serilog/serilog` 98% |
| C# | NUnit | 1 of 4 | 127 | **only `MonoGame/MonoGame`** |
| C# | MSTest | 1 of 4 | 86 | **only `peass-ng/PEASS-ng`** |
| C# | NSubstitute | 1 of 4 | 25 | **only `App-vNext/Polly`** |
| Ruby | RSpec | 4 of 4 | 1,784 | `Freika/dawarich` 86% |
| Ruby | RSpec doubles | 3 of 4 | 752 | `Freika/dawarich` 91% |
| Ruby | FactoryBot | 2 of 4 | 65 | `Freika/dawarich` 68% |
| Ruby | Capybara | 2 of 4 | 24 | `refinery/refinerycms` 71% |
| Ruby | WebMock | 1 of 4 | 76 | **only `Freika/dawarich`** |
| PHP | PHPUnit | 4 of 4 | 1,053 | `hyperf/hyperf` 46% |
| PHP | PHPUnit doubles | 4 of 4 | 26 | `hyperf/hyperf` 69% |
| PHP | Mockery | 2 of 4 | 282 | `hyperf/hyperf` 100% |
| PHP | Pest | 1 of 4 | 367 | **only `pestphp/pest`** |
| PHP | Hyperf testing | 1 of 4 | 33 | **only `hyperf/hyperf`** |
| Swift | XCTest | 3 of 4 | 40 | `apple/swift-algorithms` 70% |
| Swift | Swift Testing | 2 of 4 | 116 | `apple/swift-argument-parser` 53% |
| C++ | Catch2 | 2 of 4 | 370 | `catchorg/Catch2` 99% |
| C++ | GoogleTest | 2 of 4 | 255 | `protocolbuffers/protobuf` 95% |
| C++ | gMock | 2 of 4 | 118 | `protocolbuffers/protobuf` 91% |

## Reading procedure

1. Run `thinmint scan --format json` on each checkout of the working part that
   you compare, without building, installing dependencies, or running its test
   suite.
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

For a matched finding, the comparison records whether it relies on an assumption
(`assumed`). Such a finding cannot block a gate. The comparison ignores changes
to the locations and details of those assumptions. Witness assumptions are
compared separately.

A report that lacks a field every scan writes is rejected with exit 2. Both
reports must come from builds that record `run.request`.
