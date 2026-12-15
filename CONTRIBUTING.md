# Contributing to thinmint

Open a pull request against `main`. Describe the behavior you changed, how you verified it and any remaining limitations. Use small, original examples. Keep private source code and scan results out of contributions.

## Sign off your commits

Read the [Developer Certificate of Origin, version 1.1](https://developercertificate.org/). If you can certify your contribution, sign off each commit with your own name and email.

```sh
git commit -s -m "Describe the change"
```

Git adds a `Signed-off-by` trailer using your configured identity. Check the result with `git log -1 --format=full`. Your name and email will appear in public history.

The required `DCO-owned` status checks the original commits in your pull request. The name and email must match the author or committer as a pair. If you missed the sign-off on your latest commit, you can amend it with `git commit --amend --no-edit -s`. Only rewrite commits you own. Coordinate with collaborators before updating a shared branch.

## Verify locally

Follow the [build and test instructions](README.md#develop). For analysis changes, include a weak example and a near-identical example where a stronger check defeats the finding. Verify the evidence in both cases.
