# See Your Pull Request Review Queue on Bitbucket Data Center

This page shows how to find the pull requests that wait on you, from the
command line, without opening Bitbucket in a browser. It is the first thing to
run in the morning.

## The pull requests that wait on you

```bash
bb pr status
```

`bb pr status` lists three groups: the pull requests of the branch you have
checked out, the ones you opened, and the ones that ask for your review. The
last two cover every repository, so they work from any directory. The first
group needs a clone of a Bitbucket repository; outside one, bb reports it as
unavailable.

## Only the ones you review

```bash
bb search prs --role reviewer
```

This lists the open pull requests on which you are a reviewer, in every
repository. `--role author` lists the ones you wrote instead.

## What is still open in one repository

```bash
bb pr list --repo PROJ/my-repo --with-review-status
```

Each pull request in the list carries its open tasks and comments, so the ones
with feedback still outstanding stand out. `--with-review-status` also counts
the unresolved comment threads of each pull request. That reads the activity of
every pull request in the list, so it is slower on a long list.

## Next

- [Review a Pull Request Locally](review-pull-request.md) when a colleague's
  pull request is waiting for you.
- [Address Pull Request Review Comments and Tasks](review-feedback.md) when
  your own pull request has feedback.
