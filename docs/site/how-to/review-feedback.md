# Address Pull Request Review Comments and Tasks on Bitbucket Data Center

This page shows how to find the comments and tasks that reviewers left on your
pull request, answer them and resolve them, from the command line. Bitbucket
stores a task as a comment that blocks the merge, so the same commands handle
both.

## See what is still open

```bash
bb pr get 42 --repo PROJ/my-repo
```

`bb pr get` ends with a line that counts the unresolved comments and open tasks,
and names the reviewers who asked for changes.

## List the comments and tasks

```bash
bb pr comment list 42 --repo PROJ/my-repo --unresolved
bb pr comment list 42 --repo PROJ/my-repo --tasks-only --unresolved
```

The first command lists every comment thread and task that is still open, with
the id of each comment. The second lists only the tasks.

## Answer and resolve

```bash
bb pr comment add 42 --repo PROJ/my-repo --parent-id 1389396 --text "Fixed in the latest commit."
bb pr comment resolve 42 1389396 --repo PROJ/my-repo
```

`--parent-id` makes the comment a reply to the comment with that id.
`bb pr comment resolve` closes the thread, and a task on it.

To read a comment next to the code it is about, open the pull request in the
browser:

```bash
bb browse 42
```

## Next

- [Merge a Pull Request When the Builds Pass](merge-pull-request.md) once
  nothing is open.
