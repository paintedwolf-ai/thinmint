# Contributing to thinmint

Open a pull request against `main`. Describe the behavior you changed, how you verified it and any remaining limitations. Use small, original examples. Keep private source code and scan results out of contributions.

## Sign off your commits

Read the [Developer Certificate of Origin, version 1.1](https://developercertificate.org/). Use your real name and a reachable email address. GitHub noreply addresses do not meet this requirement. Both details will appear in public history. If you can certify your contribution, sign off each original commit, including merges where you resolve conflicts or add changes.

```sh
git commit -s -m "Describe the change"
```

Git adds a `Signed-off-by` trailer using your configured identity. Check the result with `git log -1 --format=full`. The trailer must appear in the final trailer block and match the author or committer name and email as a pair.

The required `DCO-owned` status checks sign-offs on the original commits in your pull request. It does not verify email reachability.

If you missed the sign-off on your latest commit, you can amend it with `git commit --amend --no-edit -s`. Only rewrite commits you own. Coordinate with collaborators before updating a shared branch.

## Verify locally

Follow the [build and test instructions](README.md#develop). For analysis changes, include a weak example and a near-identical example where a stronger check defeats the finding. Verify the evidence in both cases.

## Shared runners

On a developer workstation the tasks run directly. On a shared runner the operator must set `THINMINT_ADMISSION` to the absolute path of a trusted executable **before** invoking `./task`. Never unset it to get around a queue or a refusal. If configured, each verification step invokes that executable from the checkout with `run --` followed by the command and its individual arguments. The executable controls scheduling, passes through standard streams and returns the job's exit status. No scheduler is installed by thinmint.

Use `./task test:status` to inspect the queue. To cancel only your own confirmed stalled job, use `./task test:cancel -- TICKET --reason 'reason for cancellation'`. These forward `status` and `cancel TICKET --reason TEXT` to the same executable and require it to be configured.

## Structural budgets

Maintained Go files, directories, and production Go types are checked against [test/invariants/maintainability-budgets.yaml](test/invariants/maintainability-budgets.yaml) in CI. Existing oversized artifacts may stay unchanged or shrink, but new excess or growth past a hard limit fails the check.

Inspect current sizes and headroom before editing a file or directory:

```sh
THINMINT_BUDGET_INSPECT=internal/graph/lower/lower.go ./task test -- -v ./test/invariants/maintainability -run '^TestStructuralBudgets$'
```

Run the same uncached check CI runs against your base branch:

```sh
THINMINT_BUDGET_ENFORCE=1 THINMINT_BUDGET_BASE=origin/main ./task test -- -v ./test/invariants/maintainability -run '^TestStructuralBudgets$'
```

Split oversized code by responsibility. CI compares the policy against the base revision and rejects higher warning thresholds, raised or removed hard limits, and new or increased exception caps.

Each existing exception needs a cap, an owner and an architectural reason. Remove the exception when its target disappears or fits within the ordinary hard limit.
