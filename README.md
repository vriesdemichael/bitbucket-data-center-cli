# Bitbucket Data Center CLI (`bb`)

[![codecov](https://codecov.io/gh/vriesdemichael/bitbucket-data-center-cli/branch/main/graph/badge.svg)](https://codecov.io/gh/vriesdemichael/bitbucket-data-center-cli)

`bb` is the `gh`-style command line for Bitbucket Data Center. It works with pull requests,
reviews, builds, branches and repositories from your terminal, inside the git checkout you
already have. It prints one JSON document for scripts, and it ships an MCP server for AI agents.

**Data Center only.** Bitbucket Cloud (bitbucket.org) has a different API, and no `bb` command
works against it.

Here is one pull request from start to end. The branch `retry-failed-payments` was pushed from
this checkout, and CI reported its builds. `bb pr create` works out the repository, both branches
and the title from the checkout, and offers each one; pressing Enter accepts it.

```console
$ bb pr create
Using repository context from git remote "origin": PLATFORM/payments on https://bitbucket.example.com
Source branch [retry-failed-payments]:
Target branch [main]:
Title [Retry a payment that timed out]:
Created pull request #1
https://bitbucket.example.com/projects/PLATFORM/repos/payments/pull-requests/1
$ bb pr checks
Using repository context from git remote "origin": PLATFORM/payments on https://bitbucket.example.com
Using pull request #1 (the open pull request from the checked-out branch, retry-failed-payments)
lint	SUCCESSFUL	https://ci.example.com/builds/129
ci	SUCCESSFUL	https://ci.example.com/builds/128
$ bb pr merge 1
Using repository context from git remote "origin": PLATFORM/payments on https://bitbucket.example.com
Merged pull request #1
```

## Install

- **Windows:** `winget install vriesdemichael.bb`, or with Scoop:
  `scoop bucket add vriesdemichael https://github.com/vriesdemichael/scoop`, then
  `scoop install vriesdemichael/bb`
- **macOS and Linux:** `brew install vriesdemichael/tap/bb`
- **Debian, Ubuntu, RHEL and Fedora:** the `.deb` and `.rpm` packages of the
  [latest release](https://github.com/vriesdemichael/bitbucket-data-center-cli/releases/latest)
- **Anything else:** an archive for each platform, with checksums and signatures. See
  [Installation and Quickstart](docs/site/installation-and-quickstart.md).

Then store a token for your Bitbucket:

```bash
printf '%s' "$BITBUCKET_TOKEN" | bb auth login https://bitbucket.example.com --token-stdin
bb auth status
```

```text
Target Bitbucket: https://bitbucket.example.com (auth=token, source=stored)
Credential storage: keyring
```

`--token-stdin` keeps the token out of the process list and your shell history. The token is
stored in your operating system's keyring. Where no keyring is available, the login fails unless
you pass `--allow-insecure-storage`, which keeps the token in the config file in plaintext.

When something does not work, `bb doctor` reads every configuration file on its own and reports
each problem with its line. It needs no host and no network.

**Ready for daily work?** [How Do I...](docs/site/how-to/index.md) has the everyday jobs, and the
[Developer Cheatsheet](docs/site/cheatsheet.md) has the commands in tables.

## What you can do with it

- Manage repositories, permissions, hooks, branches, tags, commits, and refs.
- Work with pull requests, comments, build statuses, and merge checks.
- Run project/admin operations and cross-repository search.
- Set permissions, webhooks, default tasks and branch restrictions once per project, where Bitbucket applies them to every repository.
- Clone repositories and open repository pages quickly (`bb repo clone`, `bb browse`).

## Why teams adopt `bb`

- **Operationally safe by default**: dry-run planning for server mutations, and a confirmation before any command that deletes, removes, clears or revokes.
- **Automation friendly**: every `--json` payload arrives in the same envelope, for CI/CD and internal tooling; `--yaml` prints the same document as YAML.
- **Spec-driven API interactions**: client/server interactions are derived from Bitbucket Data Center's official OpenAPI spec.
- **Git-native ergonomics**: repository discovery from matching remotes to reduce repetitive `--repo` usage.
- **Enterprise-ready auth model**: token/basic auth with persisted server contexts and secure credential handling.
- **Live-tested command behavior**: command workflows are validated against a real Bitbucket Data Center server, not mocks alone.

## In your AI agent

`bb` ships an MCP server for AI agents. Ask an agent about a pull request, and in a client that
draws MCP Apps views, such as Claude Code in the Claude desktop app, Codex or VS Code, it answers
with the pull request itself, right in the chat:

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/site/assets/views/card-dark.webp">
  <img alt="A pull request card in the chat: its title, author and branches, who requested changes, a failed and a running build, a required build missing, two open tasks, and how many approvals and builds passed" src="docs/site/assets/views/card-light.webp" width="632">
</picture>

[Views in your agent](https://vriesdemichael.github.io/bitbucket-data-center-cli/latest/ai-and-llms/#views-in-your-agent) shows
the overview, lists of pull requests, diffs and comment threads too.
[Set Up the MCP Server in Your Client](docs/site/how-to/mcp-clients.md) says how to connect it.

## In scripts and CI

Every command prints one JSON document with `--json`, in the same envelope:

```bash
bb --json auth status
```

<!-- docs-lint: output-of bb auth status -->
```json
{
  "data": {
    "ok": true,
    "bitbucketUrl": "https://bitbucket.example.com",
    "bitbucketVersionTarget": "",
    "authMode": "token",
    "authSource": "stored",
    "credentialStorage": "keyring",
    "checks": [
      { "name": "authentication", "ok": true, "advisory": false },
      { "name": "git credential helper", "ok": true, "advisory": true }
    ]
  },
  "meta": {
    "bbVersion": "..."
  }
}
```

`ok` is the one field a script needs: false when any non-advisory check failed. `checks` entries
carry a `detail` and a `remedy` when they fail, omitted here for brevity. `authSource` is
`stored`, `env`, or `env/default` when neither a stored nor an environment credential supplied
one; `bitbucketVersionTarget` is empty unless an operator set `BITBUCKET_VERSION_TARGET`.
[Use bb in a CI Pipeline](docs/site/how-to/ci-pipeline.md) covers the rest.

## Docs

- Full docs site: <https://vriesdemichael.github.io/bitbucket-data-center-cli/latest/>
- Developer Cheatsheet & Cookbook: [docs/site/cheatsheet.md](docs/site/cheatsheet.md)
- LLM guide (`llms.txt`): <https://vriesdemichael.github.io/bitbucket-data-center-cli/latest/llms.txt>
- AI and llms.txt overview: [docs/site/ai-and-llms.md](docs/site/ai-and-llms.md)
- Setting up an agent: in Claude Code, [one plugin](docs/site/ai-and-llms.md#the-claude-code-plugin) installs the skill and the MCP server; in other agents, `bb ai skill install` installs the skill
- Installation and Quickstart: [docs/site/installation-and-quickstart.md](docs/site/installation-and-quickstart.md)
- Basic Usage: [docs/site/basic-usage.md](docs/site/basic-usage.md)
- Troubleshooting: [docs/site/troubleshooting.md](docs/site/troubleshooting.md)
- Coming from `gh`: [docs/site/gh-parity.md](docs/site/gh-parity.md)
- Advanced Topics: [docs/site/advanced/index.md](docs/site/advanced/index.md)
- Command Reference (generated): [docs/site/reference/commands/index.md](docs/site/reference/commands/index.md)
- ADR Index: [docs/site/adr/index.md](docs/site/adr/index.md)

## Compatibility and contracts

- Upgrades: [Compatibility Between Releases](docs/site/advanced/compatibility.md) says what
  only a major release changes, and how a deprecated form warns before a major removes it.
- Supported versions: every Bitbucket Data Center release Atlassian supports. The newest is
  tested on every pull request, and the older ones are verified by hand against a real instance.
  A release keeps working after Atlassian's support for it ends.
  [Bitbucket Versions](docs/site/reference/bitbucket-versions.md) says when each older release
  last passed and lists where one differs.
- API contract source: a version-pinned Atlassian OpenAPI artifact
  (`docs/reference/atlassian/bitbucket-openapi.json`). This fixes the endpoint and payload
  shapes the generated client is built from — it is the provenance of the spec, not a statement
  about which server versions work. Behavior is established by live tests, not the spec.
- CLI identity and machine contract: `bb`, with the envelope described in [ADR-064](docs/site/adr/064-machine-output-carries-no-contract-version.md)
- JSON schemas: `bb <command> --describe` says what a command's output looks like, from the binary, as an outline or, under `--json`, as JSON Schema, and the configuration file and failure envelope schemas are published in docs and versioned with releases

## For contributors

This README is an adopter-focused landing page.

- **Start here: [CONTRIBUTING.md](CONTRIBUTING.md)** — setup, the local gates, what CI checks,
  and how the live suite runs against a real Bitbucket
- Development workflows and project tasks: `Taskfile.yml`
- Decision records: `docs/site/adr/`
- Generated docs and docs tooling: `docs/site/`, `tools/cli-docs-export/`, `tools/adr-index/`

## License and platform note

`bb` is licensed under the [Apache License 2.0](LICENSE).

Atlassian Bitbucket Data Center is proprietary software.
Use of local Docker images and server instances must comply with Atlassian licensing terms.
