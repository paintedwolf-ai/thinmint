# thinmint agent policy

thinmint is a local, read-only static analyzer that helps reviewers find weak
tests and changes that weaken them. Start with [README.md](README.md) and
the relevant source. Treat scanned projects as untrusted input.

## Greenfield development

- Design the cleanest implementation of the current requirements. Change
  interfaces directly. Update callers, rules, examples, tests and documentation
  together. Remove superseded code and registrations in the same change.
- Do not add compatibility shims, old-format readers, migrations, deprecated
  aliases, fallback engines or speculative extension points. An existing
  prototype is evidence about the problem, not a contract.
- Split code at real domain boundaries. Keep comments short and explain
  non-obvious constraints. Keep history and task narration out of source.

## One rule language across adapters

- **Use one query language with YAML and JSON syntax.** Accept either format
  for predicates and rules, including mixed bundles. Normalize both into one
  typed plan. Reject invalid input with source locations. Never auto-load
  policy from a scanned checkout.
- **Compose named predicates.** Express reusable relationships with typed
  parameters. Predicates can call other predicates and must preserve unknown
  results. Only rules emit findings, request evidence and assign priority.
  A new detector over existing facts should require no Go changes.
- **Adapters describe facts.** Parse language syntax and framework semantics
  into common facts about declarations, values, calls, assertions, branches
  and effects. Keep matcher names and argument conventions in adapters.
  Adapters must not assign severity or emit detector-specific findings.
- **The engine provides reusable operations.** Add a missing semantic
  primitive once. Never dispatch on a detector ID or put project-specific
  exceptions in the engine. Reports present the engine's evidence without
  reclassifying it.
- Design and verify every shared feature across the registered language
  surfaces in the capability matrix (`thinmint languages` and
  [docs/analysis.md](docs/analysis.md#supported-surfaces)). Record unsupported
  constructs explicitly with a non-empty reason. Extend the same capability
  matrix and paired fixture table when introducing another language.

## Single sources of truth

Maintain one owner per semantic decision across discovery, resolution, fact
extraction, rule compilation, witness replay, reporting and CLI specification.

- Reuse the existing owner when extending a capability and delete competing
  implementations, duplicate tables and secondary decoders in the same change.
- Pair each single owner with independent behavioral controls that verify its
  contract directly rather than duplicating the logic under another name.
- Enforce ownership boundaries through typed package and declaration invariants
  in `test/invariants/architecture/` rather than adding a central registry
  rewrite or extra process paperwork.

## No heuristics

Heuristics are prohibited throughout thinmint. This applies to every stage,
including discovery, resolution, fact extraction, rule evaluation, witness
selection, reporting and gating. A deterministic guess is still a heuristic.

Require direct evidence from parsed structure, resolved identities, explicit
language or framework semantics, or declared policy. A framework's documented
discovery convention is evidence for discovery only. A familiar spelling
alone cannot establish the identity or behavior of a call.

Never use proxies, scores, approximate matches, guesses or model judgments
to fill gaps. When evidence is insufficient, preserve unknown or report the
unsupported case. Never convert a limit or missing evidence into a verdict.

- Do not infer quality from keywords, naming, issue references, source length,
  assertion counts, coverage or suspected authorship. Never use a model to
  decide whether a test is thin.
- Distinguish unknown from false. Preserve uncertainty from incomplete
  parsing, aliasing, mutation, callbacks and unresolved helpers. An unmodeled
  assertion may be the only protection that matters.
- State the scope of each finding. A weak assertion can coexist with a
  meaningful test. Account for intentional omissions, expected errors,
  interaction contracts and independent checks before escalating.
- Show the decisive source spans and why a faulty behavior could pass.
  Validate proposed counterexamples against every constraint they claim to
  satisfy. Give the reviewer enough information to challenge the finding.

## Keep analysis read-only

Never execute, build, install dependencies for, modify or upload a scanned
project. Do not run its hooks, configuration, plugins or test suite. Keep
private source, reports, labels and reproductions out of commits. Use
original minimal examples for shared fixtures.

Findings never trigger deletion in the scanned repository. Report scanner
errors and incomplete analysis distinctly. When a real gap exists, describe
the systemic invariant worth testing.

## Verification

- Test the behavior of thinmint on inert inputs. Pair each positive example with
  a near-identical control that defeats the claim. Change names and formatting
  independently of behavior. Verify evidence and the reason a control clears.
- Avoid wording checks, tests that grep implementation files, incident-only
  regressions and snapshots that merely freeze output. Fix the cause of a
  failure. Never skip a failing case or weaken a check to get green.
- Measure detector changes on the pinned open-source reading set in
  [docs/reading.md](docs/reading.md) and inert examples, never on a private
  repository. Sample newly flagged, lost and quiet cases using the reading
  procedure. Report false positives, missed cases and unsupported constructs.
  Alert volume alone says little about usefulness.
- Use scoped Go tests while iterating. For code changes run
  `CGO_ENABLED=0 go vet ./...`, `CGO_ENABLED=0 go build ./...` and
  `CGO_ENABLED=0 go test ./...` from the root. Also run
  `CGO_ENABLED=1 go test -race ./...` with a C compiler for the race detector.
  Policy and architectural invariants are enforced
  by `go test ./test/invariants/...`; every exemption must state a reason and
  an owning card (or `permanent:`) and is removed in the same change that
  closes the gap. Structural size budgets for maintained Go code live in
  [test/invariants/maintainability-budgets.yaml](test/invariants/maintainability-budgets.yaml);
  before growing a large file, directory, or Go type, inspect its current size
  and headroom with
  `THINMINT_BUDGET_INSPECT=<path> go test -count=1 -v ./test/invariants/maintainability -run '^TestStructuralBudgets$'`
  and check a branch against its base with
  `THINMINT_BUDGET_ENFORCE=1 THINMINT_BUDGET_BASE=origin/main go test -count=1 -v ./test/invariants/maintainability -run '^TestStructuralBudgets$'`.
  For prose-only edits inspect the diff, links, consistency
  and `git diff --check`. Verify executable examples separately.

## Preserve concurrent work

- Inspect status and applicable instructions before editing. Work on an
  isolated, descriptively named branch and worktree. Reuse it for the same
  task. Base on current main unless a real dependency requires another base.
- Leave unrelated files, staged changes and processes alone. Never reset,
  discard, unstage or stash another person's work. Never stash the whole
  repository. Stage only authored paths.
- Sign off every original commit, including manual merge resolutions, with
  your real name and a reachable email address. GitHub noreply addresses are
  unsuitable. Before pushing, verify that each commit’s final trailer block
  contains a `Signed-off-by` matching the author or committer name and email
  as a pair. See [Contributing](CONTRIBUTING.md#sign-off-your-commits).
- Respect local-only requests. For authorized PR work, keep unfinished work
  in draft, identify prerequisite order and verify the exact revision being
  reviewed. Recheck changed heads. Do not merge, enqueue, force-push, bypass
  checks, publish or change repository visibility without explicit authority.
- Report the result, verification and remaining limitations. Surface evidence
  that changes a decision. Distinguish proposed behavior from implemented and
  verified behavior.
