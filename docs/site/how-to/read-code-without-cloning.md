# Read a File Without Cloning the Repository on Bitbucket Data Center

This page shows how to read a file, or compare two branches, in a Bitbucket
Data Center repository without cloning it. bb asks Bitbucket's REST API for
the content, so a large repository costs no download.

## Print a file

```bash
bb repo cat src/config.yaml --repo PROJ/my-repo --at main
```

`bb repo cat` writes the file to standard output as it is stored, so you can
pipe it into other tools. `--at` takes a branch, a tag or a commit id; without
it, bb reads the repository's default branch.

```bash
bb repo cat src/config.yaml --repo PROJ/my-repo --at v1.2.0 | grep timeout
```

## Compare two branches

```bash
bb repo compare feature/my-work main --repo PROJ/my-repo --diff
```

This prints, as a unified diff, what `feature/my-work` adds to `main`. Name the
branch you are asking about first. Without `--diff`, the command lists the
commits instead.

## Open the file in the browser

```bash
bb browse src/config.yaml --repo PROJ/my-repo
```

## Next

- [`bb repo`](../reference/commands/repo.md) in the command reference, for the
  other commands that read a repository over REST.
