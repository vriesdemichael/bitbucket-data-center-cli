# Merge a Pull Request When the Builds Pass on Bitbucket Data Center

This page shows how to check whether a pull request can merge, and how to merge
it from the command line, either now or automatically once its builds pass.

## Check what still blocks it

```bash
bb pr get 42 --repo PROJ/my-repo
bb pr checks 42 --repo PROJ/my-repo
bb build required list --repo PROJ/my-repo
```

`bb pr get` shows the approvals and the comments and tasks that are still open.
`bb pr checks` shows the builds of the pull request's latest commit.
`bb build required list` lists the builds the repository requires before a
pull request can merge.

## Merge it once the builds pass

```bash
bb pr auto-merge enable 42 --repo PROJ/my-repo --strategy rebase-ff-only
```

With auto-merge on, Bitbucket merges the pull request itself as soon as its
merge checks pass, such as the required approvals and builds. Without
`--strategy`, auto-merge uses `no-ff`. `bb pr auto-merge disable` turns it off
again.

## Merge it now

```bash
bb pr merge 42 --repo PROJ/my-repo
bb pr merge 42 --repo PROJ/my-repo --strategy squash
```

Without `--strategy`, the merge uses the repository's default strategy.
Bitbucket refuses a strategy that the repository has not enabled. The
strategies are `no-ff`, `ff`, `ff-only`, `rebase-no-ff`, `rebase-ff-only`,
`squash` and `squash-ff-only`.

`bb pr checks` also reports the builds in its exit code, so a script can merge
only when no build failed and none is still running:

```bash
bb pr checks 42 --repo PROJ/my-repo && bb pr merge 42 --repo PROJ/my-repo
```

## Next

- [Use bb in a CI Pipeline](ci-pipeline.md) to wait for the builds and merge
  from a pipeline.
- [Dry-Run Planning](../advanced/dry-run-planning.md) to check what a merge
  would do before running it.
