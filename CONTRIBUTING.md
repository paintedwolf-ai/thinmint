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

One-time repository settings (configured by the owner):

- Create the protected environment `release-publication`, limited to `v*` tags, with required reviewers.
- Add the four secrets to `release-publication`: `CLOUDFLARE_ACCOUNT_ID`, `CLOUDFLARE_API_TOKEN`, `R2_BUCKET`, and `HOMEBREW_TAP_TOKEN`. The owner of `HOMEBREW_TAP_TOKEN` must be allowed to push directly to the protected `main` branch of `paintedwolf-ai/homebrew-tap`, with write access to that repository only.
- Enable immutable releases on the repository.

Pushing a `vX.Y.Z` tag already makes that version available through `go install` before `release-publication` is approved. On a tag push, `.github/workflows/release.yml`:

1. Builds and cross-checks Linux and macOS (`amd64` and `arm64`).
2. Runs the offline release script tests in `verify`.
3. Waits for `release-publication` approval, then in the serialized `publish` job checks that all four secrets are present, uploads `NOTICES` and the four binaries to `thinmint/releases/vX.Y.Z/` (`SHA256SUMS` last), verifies every file from `https://downloads.paintedwolf.dev/thinmint/releases/vX.Y.Z/`, creates and publishes the immutable GitHub release, and updates `Formula/thinmint.rb` in `paintedwolf-ai/homebrew-tap`.

Re-running a failed tag accepts identical bytes already uploaded and refuses different bytes.
