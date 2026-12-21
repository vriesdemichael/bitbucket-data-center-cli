# Review a Pull Request Locally on Bitbucket Data Center

This page shows how to check out a colleague's pull request, read its changes
and run its tests on your own machine, and then approve it or ask for changes,
all from the command line.

Run these commands inside a clone of the repository. bb then knows the
repository from the clone, so the commands need no `--repo`.

## Check out the pull request

```bash
bb pr checkout 42
```

This fetches the pull request's branch and switches to it, so you can build it
and run its tests. A pull request from a fork works the same way: bb fetches
the branch from the fork. `--branch review/42` picks another name for the local
branch, when you already have a branch of the same name.

## Read the changes and the open comments

```bash
bb pr diff 42
bb pr comment list 42 --unresolved
```

`bb pr diff` prints the changes as a unified diff. `bb pr comment list
--unresolved` shows the comment threads and tasks that are still open, so you
do not repeat a point someone already made.

## Approve, or ask for changes

```bash
bb pr review approve 42
bb pr review set 42 NEEDS_WORK
```

You hold one review status on a pull request, so asking for changes replaces an
approval you gave earlier, and the other way round.

To leave a comment on a line of the diff, add it with `bb pr comment add` and
`--path` and `--line`, or open the pull request in the browser:

```bash
bb pr comment add 42 --path src/main.go --line 120 --text "This can return nil."
bb browse 42
```

## Next

- [Merge a Pull Request When the Builds Pass](merge-pull-request.md)
- [`bb pr review`](../reference/commands/pr.md) in the command reference
