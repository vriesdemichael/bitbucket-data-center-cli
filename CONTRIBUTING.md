# Contributing

Thanks for considering a contribution.

This project validates command behaviour against a **real Bitbucket Data Center
instance** rather than against mocks. That instance is provisioned and licensed
automatically, so you can run the full test suite locally with no Atlassian
licence and no repository secrets — the same suite that runs on your pull
request.

## Prerequisites

| Tool | Why |
|---|---|
| **Go** (the version `go.mod` names) | building and testing |
| **[Task](https://taskfile.dev)** | every workflow in this repo is a `task` target |
| **Docker** | runs the local Bitbucket instance for live tests |
| **Bash** + **curl** | `scripts/bootstrap-bitbucket.sh` needs both |
| **~6GB disk, ~4GB RAM** | the Bitbucket instance is a real JVM application |

Recommended, not required: [lefthook](https://lefthook.dev) runs the unit tests
before each commit and the fast gates before each push, and
[uv](https://docs.astral.sh/uv/) builds the documentation site, which one of
those gates checks. Without them CI runs the same checks, only later. uv fetches
the Python it needs itself; building, testing and the live suite need none.

Install Task with:

```bash
go install github.com/go-task/task/v3/cmd/task@latest
```

Install the git hooks with:

```bash
lefthook install
```

On Windows, run the shell scripts from Git Bash or WSL. Line endings are handled
for you: `.gitattributes` pins the whole tree to LF regardless of your
`core.autocrlf` setting.

## First run

```bash
git clone https://github.com/vriesdemichael/bitbucket-data-center-cli
cd bitbucket-data-center-cli
go build ./cmd/bb
task test:unit
```

Unit tests need no network and no Bitbucket instance. If they pass, you have a
working environment.

## Running the live suite

This is the gate that matters, and it is the one most changes need.

```bash
task test:live
```

`task test:live` starts the local stack first when it is not running, with
`task stack:up`, which also enables basic authentication: Bitbucket 10 disables
it by default even once it reports `RUNNING`. The first start downloads roughly
800MB of Bitbucket artifacts and takes a few minutes; later starts reuse a
cached volume. A full run takes about four minutes. `task stack:down` when you
are finished.

Each checkout has its own instance. In a linked git worktree it runs on ports
Docker assigns, so parallel work neither shares nor restarts one container; see
[`docker/README.md`](docker/README.md#one-instance-per-checkout).

**The instance's licence lasts three hours.** The Atlassian Plugin SDK issues it
on each start. The container stops itself when the licence is 2h58m old, two
minutes before it runs out, and the next `task test:live` starts it again with a
new one.

```bash
task stack:status
```

```text
SDK licence: the instance stops itself in 148m; 'task stack:up' then starts it with a new one
```

`task test:live` also starts an instance again once it is 2h40m old, so a run it
starts has at least eighteen minutes before the stop; the live suite refuses a run
started some other way from 2h45m. `task stack:restart` issues a fresh licence
straight away. An expired licence does not look like one: Bitbucket keeps
reporting `RUNNING` and only refuses writes, so the symptom is a `git push`
failing partway through seeding with `License limit exceeded`. See
[`docker/README.md`](docker/README.md).

## Making a change

**Branch from `next`.** `next` is the default branch, and every change that is
ready to ship targets it. It collects work into the next release, which is at
most a week away; `main` moves only when a maintainer promotes `next` to it
(ADR-066). Work that will not be ready within that week, such as a large feature
or a breaking change, is pooled on a `feature/<name>` branch first, and reaches
`next` by pull request once it can ship. A change reaches `next` through a pull
request, except a branch of more than 100 commits: GitHub cannot rebase-merge
one that long, so it lands as a fast-forward push. Never open a pull request
against `main`.

**Use [Conventional Commits](https://www.conventionalcommits.org/).** The commit
type decides the version of the release your change ships in, so it is worth
getting right:

| Type | Effect on release |
|---|---|
| `feat` | minor version |
| `fix`, `perf`, `revert` | patch version |
| any type with `!`, or a `BREAKING CHANGE:` footer | major version |
| `ci`, `chore`, `docs`, `style`, `refactor`, `test`, `build` | **no release** |

Non-releasing commits are not second-class — they simply ship with the next
`feat` or `fix` rather than publishing a version of their own. Reserve `!` for
changes that actually break the CLI contract: a removed or renamed command or
flag, a changed exit code, or a change to the JSON or YAML document a command prints.

**Deprecate before you break.** To rename or remove a flag, a command or a
field, keep the old form working and hidden, and register a deprecation for it
in `internal/deprecation`, so that it warns. That commit is a `feat`. The removal
waits for the first major release at least three months later, and that is the
`!` commit. Only a refactor of a whole area breaks in one major without a
deprecation first. Either way, the removed form keeps failing with an error that
names its replacement ([ADR-084](docs/site/adr/084-a-removed-flag-warns-for-one-major.md)).

**Keep history linear.** Rebase onto `next`, or onto the `feature/*` branch your
work is pooled on; never merge either into your branch. The repository requires
linear history on `next` and `main` and merges pull requests by rebase only, so a
merge commit cannot land.

```bash
git fetch origin && git rebase origin/next
```

**Add a live test for new commands.** A command with no live test — or one whose
only live test skips when the call fails — is treated as uncovered and fails CI.
This is deliberate: `bb pr task *` called an endpoint Atlassian removed in
Bitbucket 8.0 and CI stayed green for years because the test skipped on error. A
skipped test is not a passing test.

```bash
task quality:command-reach:update
git add docs/quality/command-reach.json
```

**Regenerate committed artifacts you affect.** The command reference, ADR pages,
and JSON schemas are generated and verified in CI:

```bash
task docs:generate
```

**Documented commands must actually work.** Every `bb ...` line in a ```` ```bash ````
block is parsed against the real command tree, so an example using a flag that
does not exist fails the build:

```bash
task docs:lint
```

Write examples in shell-tagged blocks so they are checked — an untagged block is
invisible to the linter, which avoids the check rather than passing it. If an
example is *meant* to be invalid, mark the block with
`<!-- docs-lint: expect-invalid -->`; that inverts the check, so it also fails if
the command later becomes valid.

## Before opening a pull request

```bash
task quality:verify
task test:unit
task docs:validate
```

`quality:verify` includes the formatting and line-ending gates, so the usual fix
for a failure there is:

```bash
task quality:format
```

### Line endings

`.gitattributes` pins every file to LF, in the repository and in your working
tree, on every platform. You do not need to set `core.autocrlf`, and setting it
will not override this.

This is not a style preference. Before it existed, line endings varied file by
file depending on whether git had checked a file out or a tool had rewritten it,
which broke three things at once: `gofmt -l` reported 188 of 248 Go files as
unformatted, tools parsing repository text saw a stray `\r` inside the last
token, and `docker/harness/start-bitbucket.sh` — which the Dockerfile copies
into a Linux image — acquired a CRLF shebang and failed with
`$'\r': command not found`.

CI checks that no committed file contains a carriage return. If it ever fails:

```bash
git add --renormalize .
```

### What the git hooks actually do

Both hooks are heavier than most projects', and neither is hung when it appears
to stall. [lefthook](https://github.com/evilmartians/lefthook) runs them; they
install with `lefthook install`.

**`pre-commit` — under a minute on a warm cache.** Runs `task test:unit`, which is the
whole non-live Go test suite across `./cmd/...`, `./internal/...` and
`./tools/...`. Not a fast subset of tests related to your change: all of them,
on every commit. `internal/cli` alone accounts for most of it. Amending several
times in a row pays this each time.

**`pre-push` — well under a minute.** Runs `task docs:validate` and
`task quality:verify`: ADR validation, the OpenAPI spec-coverage and CLI
live-coverage baselines, and a check that generated docs are current. All of it
is static analysis, so it needs no Bitbucket instance and works on a fresh
clone.

The full coverage gate deliberately does **not** run here. CI runs it on every
pull request, including from forks, so running it again before every push
duplicated CI at roughly eight minutes per attempt. Run it yourself when you
want it — before a large change, for instance:

```bash
task stack:up
task quality:coverage
```

Do not bypass hooks with `--no-verify`.

### Chasing a patch-coverage failure locally

Patch coverage is the gate contributors hit most: at least 85% of the lines your
branch changes must be covered. When it fails, the report names the lines:

```
FAIL: patch coverage 72.63% is below required 85.00% (394 coverable lines >= 30)

Uncovered changed lines (108):
  internal/cli/cmd/auth/gitcredential.go:52-53,68-70,128-130
  internal/config/config.go:754-756
```

You do **not** need to re-run the suite to iterate on this. The gate reads the
coverage profiles left in `.tmp/`, so once you have run it once, re-evaluating
against your latest commits takes seconds:

```bash
task quality:coverage:replay COVERAGE_BASE_REF=origin/next
```

That recomputes the diff against the branch you work from and re-applies every threshold
using the profiles already on disk. Add tests, `go test` them, then re-run
`task test:unit:coverage` (about a minute) and replay — only a change that
alters *live* behaviour needs `task test:live:coverage` again.

Doing this locally is worth the setup. On CI the same loop costs a full
live-suite run per attempt, and the profile stays on a runner you cannot
inspect.

### What is not enforced, and is still expected

Some conventions this project relies on have no hook or CI check behind them.
They are still expected, and a reviewer will ask:

- **Conventional Commit subjects.** No `commit-msg` hook validates them, so
  nothing stops a malformed subject locally. The release workflow parses commit
  subjects to decide whether to publish, so a wrong type has a real effect —
  see the table above.
- **Tests for `tools/`.** The coverage gate is scoped to `cmd/` and `internal/`,
  so a change under `tools/` reports "no coverable changed lines" and passes
  whatever you do. Write the tests anyway when the code has logic worth testing:
  parsing, tokenising, path resolution, arithmetic. Skip `main()` and flag
  plumbing — a test there proves nothing, and the point is not to chase a
  percentage.

  The reason is asymmetry, not tidiness. A tool that shells out or reads a file
  fails loudly on the next run. A tool that *computes* fails quietly and
  wrongly, and `tools/quality-report` produces the numbers every other gate
  reads — a bug there makes CI pass when it should not. ADR-049 has the
  reasons for leaving `tools/` out of the gate.

## What CI checks

CI runs on every pull request into `next`, `main` or a `feature/*` branch, and on
every push to them.

| Job | What it does |
|---|---|
| ADR Validation | checks that every decision record in `docs/site/adr/` is well formed |
| Unit Tests | formatting, line endings, `golangci-lint` against the pinned version, non-live tests, that the live-tagged tree compiles, that generated artifacts are current, and that every documented `bb ...` invocation parses |
| Unit Tests (windows-latest), Unit Tests (macos-latest) | the non-live tests, natively on Windows and on macOS |
| View Tests | draws the MCP views in headless Chrome (`task test:views`) |
| Update End to End | on Linux, macOS and Windows, a bb built from the branch updates itself from a mirror serving a published release, verifies it and replaces its own binary |
| Shell Completion | completes in bash, zsh, fish and PowerShell (`task completion:shells`) |
| Release Artifacts | builds every release archive and Linux package, and checks each binary's SBOM against the archive it describes |
| Docs Site | builds the MkDocs site |
| Live Integration Tests | starts Bitbucket and runs the live suite |
| Coverage Gates | global and patch coverage thresholds, against the profiles the live job produced |
| Codecov | publishes coverage history and the README badge |
| CI Complete | passes only when every job above did; it is the one status branch protection requires |

Coverage gates are a separate job from the live suite on purpose: they fail for
unrelated reasons, and reporting a patch-coverage breach as "Live Integration
Tests failed" sends you looking for a broken test that does not exist.

Live tests **run on pull requests from forks**. If they fail on your PR, the
failure is real — please do not assume it is infrastructure.

## Things that will bite you

Collected from actually doing this, not hypothetical:

- **A test that runs `git` works on a directory it created, normally
  `t.TempDir()`, with a scoped environment.** Git exports `GIT_DIR` to every
  hook it runs, and honours it over `-C`, so a raw
  `exec.Command("git", "-C", tmpdir, "init")` running under `pre-commit`
  reinitialises *this* repository instead; `execgit.ScopeFreeEnv()` strips the
  variables that do that. A package whose tests start git installs
  `gittest.Guard` in its `TestMain`, which keeps git from finding this
  repository and fails the package if its configuration changes. A test that
  missed both once wrote an `http.extraHeader` credential into the project's
  `.git/config` and broke every push to GitHub. AGENTS.md has the detail.
- **Line endings on Windows.** `.gitattributes` pins every file to LF, in the
  repository and in your working tree, so `core.autocrlf` cannot change what
  you commit. A tool that writes CRLF anyway shows up in `git diff`; put it
  back with `git add --renormalize .`.
- **New commands must be classified for `--dry-run`** in
  `internal/cli/dryrun.go`: a server mutation in `dryRunProfiles`, a command
  that changes this machine in `clientLocalMutatingCommands`.
  `TestAllCommandsExhaustivelyClassifiedForDryRun` fails otherwise.
- **Use `-count=1`** when testing config loading or environment variables; Go's
  test cache will otherwise mask state pollution.

## Where the deeper detail lives

- [`AGENTS.md`](AGENTS.md) — repository-specific mechanics and gotchas. Written
  for AI agents, but the content applies to anyone.
- [`docs/site/adr/`](docs/site/adr/) — architecture decision records. If you
  want to know *why* something works the way it does, it is usually there.
  Relevant here: ADR-065 (what the quality gates measure), ADR-006 (conventional commits),
  ADR-016 (test classification), ADR-025 (git discipline), ADR-026 (PR
  readiness), ADR-033 (release automation), ADR-043 (the test instance).
- [`docker/README.md`](docker/README.md) — the local Bitbucket stack.

## Reporting bugs

Open an issue and pick **Bug report**. It asks for `bb --version`, the exact
command and what you expected instead. For unexpected behaviour,
`--log-level debug --log-format jsonl` gives a diagnostic trace worth attaching.

Anything that is not a bug — a feature, a question, an idea worth arguing about —
goes in a blank issue. Those are deliberately unstructured and there is no form
to fill in. Discussions are not enabled here, so issues are the venue for design
conversation too.

For security vulnerabilities, see [`SECURITY.md`](SECURITY.md) — please do not
open a public issue.

## Opening a pull request

The template asks for three things, and deliberately not for a checklist: CI
already runs the gates listed under [What CI checks](#what-ci-checks) and knows
whether they passed better than a ticked box does.

What it does ask for is what no gate can work out on its own — what the change
does, **why** the current behaviour was wrong, and whether the change is a
*decision* that needs an ADR in `docs/site/adr/`. Contracts, defaults, the
meaning of a flag and the shape of parsed output are all decisions; a bug fix
that restores documented behaviour is not.

## Writing a decision record

A record states a rule as it holds now. It is `NNN-slug.md` in `docs/site/adr/`,
opens with `# ADR-NNN: Title`, gives the rule first and then why it holds, in
prose, and may end with a `## Not chosen` list of `- **Alternative**: why not`.

- When the rule changes, change the record. How it came to change is in git,
  not in the record.
- When a rule no longer holds, delete the record and every mention of its number;
  `TestEveryADRMentionHasARecord` fails on one left behind. A number is never
  used again.
- Say each thing once. A `Not chosen` entry gives a reason the body does not
  already give; one that repeats the body is cut.
- Keep it short. Every sentence states a rule, a reason it holds, or what to do;
  an agent carries what it reads in its context.
- After adding or deleting a record, run `task docs:export-adr-index`, and
  `task quality:validate-decisions` to check its shape.

## Code of conduct

Participation is covered by the [Code of Conduct](CODE_OF_CONDUCT.md). In short:
argue about the code as much as you like, not about the person.
