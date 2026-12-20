---
search:
  boost: 0.3
---

# ADR-081: An issue closes when its fix merges to next

An issue closes when the change that fixes it merges to `next`, which ships within a week (ADR-066). GitHub closes an issue when a commit naming it with a closing keyword reaches the default branch, which is `next`. `next` takes rebase merges, so what lands is the commit message, not the pull request description: put the keyword in the body of the commit that fixes the issue. Close by hand what a keyword missed.

Write one keyword per issue, `Closes #1, closes #2`: GitHub reads `Closes #1, #2` as one reference and closes only the first. Do not label an issue with the release it ships in, and do not mirror a milestone as sub-issues of a tracking issue; both put the same work in two places, and the copy is the one that goes stale.

A reporter reads the issue, not the milestone. With `next` at most a week from a release, a closed issue tells them the fix is on its way, and the notes of the release that carries it list the commit that closed it.

## Not chosen

- **Keep an issue open until its release is published, labelled "staged on next"**: Suited a `next` that integrated for weeks. For a week, a label, a comment on every fix and closing by hand after each release cost more than the wait they explain.
- **Label each release separately, such as staged-for-v4**: Every release then leaves behind a label that means nothing afterwards.
