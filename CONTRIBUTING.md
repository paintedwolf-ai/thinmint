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

## Releasing

The repository enables GitHub immutable releases. Before pushing a tag, set the version in the README's CI example to it. Pushing a `vX.Y.Z` tag builds all four platforms, checks their version output and checksums, and publishes the release to GitHub Releases without a further approval step. Never move or reuse a pushed tag, even if its build failed, because `go install` already serves it: take the next version.
