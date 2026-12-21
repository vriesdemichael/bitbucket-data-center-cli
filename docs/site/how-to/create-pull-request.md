# Create a Pull Request from the Command Line on Bitbucket Data Center

This page shows how to open a pull request from your terminal once your branch
is pushed, and how to follow it until it is ready for review.

## Create it from your clone

```bash
bb pr create
```

Inside a clone, `bb pr create` works out what you do not tell it. The source is
the branch you have checked out, the target is the repository's default branch,
and the title is the subject of the branch's commit when the branch holds one
commit. At a terminal, bb offers each of these for you to accept or change.
The default reviewers and code owners that Bitbucket reports for the change are
added as reviewers.

## Name everything yourself

```bash
bb pr create --repo PROJ/my-repo --from-ref feature/my-work --to-ref main \
  --title "Add payment retries" --reviewers alice,bob
```

Use the flags when you are not in a clone, or when the source, the target or
the title should be something else. `--description` adds a description.

## Open it as a draft first

```bash
bb pr create --repo PROJ/my-repo --from-ref feature/my-work --to-ref main \
  --title "Add payment retries" --draft
bb pr checks 42 --repo PROJ/my-repo
bb pr ready 42 --repo PROJ/my-repo
```

A draft tells reviewers that the work is not finished. `bb pr checks` shows the
builds of the pull request's latest commit. When the builds pass and the work
is done, `bb pr ready` marks the draft ready for review.

## Next

- [Address Pull Request Review Comments and Tasks](review-feedback.md) when the
  reviewers answer.
- [`bb pr create`](../reference/commands/pr.md) in the command reference lists
  every flag, including the ones for a pull request from a fork.
