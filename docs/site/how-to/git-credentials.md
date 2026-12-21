# Let Git Push and Pull Through bb on Bitbucket Data Center

This page shows how to let `git push`, `git fetch` and `git pull` authenticate
to Bitbucket Data Center with the credential you stored with `bb auth login`,
so git does not ask for a password and no token is written into a repository.

## Why git needs it

bb talks to Bitbucket's REST API with your stored credential. Plain git
contacts Bitbucket itself and does not go through bb, so it needs a credential
of its own.

## Set it up once

```bash
bb auth setup-git
```

This registers bb as git's credential helper for your Bitbucket host, in your
global git configuration. From then on, git asks bb for the credential whenever
it contacts that host, in every clone. Git never offers the credential to any
other host.

To set it up for the current repository only, or to replace a credential
helper that git already has for the host:

```bash
bb auth setup-git --global=false
bb auth setup-git --force
```

## Next

- [Git Authentication](../advanced/git-authentication.md) explains how the
  helper works, and what to do when git still asks for a password.
