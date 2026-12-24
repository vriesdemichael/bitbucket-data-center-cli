# Client tests

This folder runs bb's MCP views in real AI clients. The harness that does it is [mcp-client-tests](https://github.com/vriesdemichael/mcp-client-tests), and this folder is its consumer folder: it tells the harness how to start bb and what to do in each client. The harness runs each client in a container, with a scripted model in place of a real one and no account, and compares what the client did with the expected results in `expected/`.

The harness's pages for agents describe every file, field and check: [docs/agents](https://github.com/vriesdemichael/mcp-client-tests/tree/main/docs/agents). Read them at the release that `.github/workflows/client-tests.yml` names, at `https://github.com/vriesdemichael/mcp-client-tests/tree/<release>/docs/agents`, because `main` may describe what that release lacks.

## The files

| File | What it holds |
|---|---|
| `clienttests.json` | The scenarios: what the scripted model calls in each conversation, and what each view must show. |
| `mcp.json` | How the harness starts bb: `bb ai mcp serve --allow-writes --elicitation-opt-in`, so that a tool that decides a merge asks the person in the client. |
| `compose.yaml` | The server's container: a Debian with bb's Linux build, which reaches the checkout's Bitbucket through Docker's host gateway. |
| `expected/` | What each client surface is expected to measure, one file each, accepted from a run. |
| `bin/`, `server.env`, `out/` | Written by `scripts/client-tests.sh prepare` and by a run, and never committed. |

The scenarios open `VIEW/ledger` pull request 1, "Round amounts to cents", which `scripts/client-tests.sh seed` makes on the checkout's Bitbucket. `check_views` is the scenario that matters most: its page measures what the client lets a view do, and the harness reads its report into the rows "What the host lets a view do".

`confirmation` calls `disable_auto_merge`, which asks the person first. The pull request has no auto-merge, so accepting changes nothing in Bitbucket, and the next client surface finds it as it was. Two clients cannot let the person answer, and the scenario's `expect_error` makes bb's error the right answer in both. `claude -p` closes every question without showing it, so bb answers that the call did not run. Claude Desktop does not declare questions as a form, so bb answers with error -32021, as ADR-103 decides.

`review_prompt` runs bb's `review_pull_request` prompt, and `attach_pull_request` and `attach_diff` attach bb's resources to a message: the pull request, which bb lists because the admin opened it, and its diff, through its template and bb's completions. Claude Code and Goose run a server's prompt, and only Claude Code's terminal attaches a resource, so these rows read `not here` in the other clients. The prompt's arguments hold no space, because both clients divide what the person types at each space.

Two of these rows fail, for reasons outside bb. Goose refuses a prompt whose messages do not alternate between the person and the model. bb's prompt gives the instruction and each resource it embeds as separate messages from the person, which MCP allows, and the row's note quotes what Goose wrote. Claude Code's terminal asks bb for each value of the diff's template and offers it to the person, but it does not read a resource that a template's address names. The model gets the diff's address alone, so `attach_diff` fails there.

Each message is written as a person would type it, and the model answers in a sentence, so the screenshot that a run takes of each conversation can go in the docs as it is. The words are how the scripted model finds the call, so two messages that do different things never share their words.

Of the two presses that open a link, the Links tile answers the client's question with `cancel` and the https press with `open`, so both answers are tried. The links are pressed before Full screen, because Claude Desktop's Code tab offers no full screen and its scenario stops at that press.

## Running a client

The run needs Docker Engine 28 or later on an amd64 machine, internet access, and this checkout's Bitbucket:

```sh
task stack:up
task test:clients CLIENT=vscode
```

Leave `CLIENT` out to run every client, one after another. The client is one of `vscode`, `codex`, `claude-desktop`, `claude-code` and `goose`. Each run is left in `out/<client>/`, with its screenshots, the text each view drew and its logs, and the last lines of the output give the verdict.

A local run reaches Bitbucket on another port than CI does, so the checks whose value holds Bitbucket's address differ from the expected files. Compare such a run by reading the differences, and accept only from a CI run.

## In CI

`.github/workflows/client-tests.yml` runs every client, each in a job of its own, on a pull request that changes `internal/mcp/` or this folder, on every push to `next`, and by hand. Each job uploads an artifact, `clienttests-<client>`, whose `report.html` shows each view as the client drew it beside its checks. The workflow is not part of CI Complete, so a failed client does not block a merge.

## Accepting a change

A difference is a change of behaviour. Fix it, or accept it when it is meant, and say in the pull request which checks changed and why. Never accept a run to make a failure go away.

To accept a CI run, download the client's artifact, put the client's folder at `out/<client>`, and write the expected files from it with the image the workflow uses:

```sh
image=$(bash scripts/client-tests.sh image)
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD/tests/clients:/consumer" -w /consumer \
  --entrypoint clienttests "$image" verify -accept -expected expected out/vscode
```

Commit the expected files in the pull request that changes the behaviour they describe.

## Upgrading the harness

Dependabot proposes a new release of the harness by moving the workflow's pinned commit and the release named in the comment beside it. The workflow and `scripts/client-tests.sh` take the image from that release. A release that moves a client to a new version changes that client's expected files: read the release note, run every client, and accept each difference that the note explains.

A release can also change the words of a note beside a check, without changing the check. Such a note is no difference, so the client still passes. `verify` lists each of these notes after its verdict, and in CI the job summary lists them for each client, also for a client that passed. Accept the run when it lists a note, so that the expected files explain each check as the run does.
