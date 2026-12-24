# AI and LLMs

Two ways an agent works with `bb`: it runs the CLI, or it connects to the MCP
server the CLI ships.

## The MCP server

`bb ai mcp serve` speaks the Model Context Protocol over stdio, so an IDE or
agent framework calls typed tools instead of parsing command output. It offers
the tools that read, and with `--allow-writes` the ones that change Bitbucket
too; your client decides whether a call runs, as it does for its own tools. With
`--elicitation-opt-in`, the ones that change whether or when a
pull request merges, and creating a tag, also ask you to confirm each call in
the client before they run, and a client that cannot show that confirmation
cannot use them.

Pull requests, their diffs and open threads, files and commits are also
resources you can attach in the client, and prompts such as "review a pull
request" bring them along. The client completes their project, repository, pull
request, path and ref as you type. bb reads them with its own credentials, so
the client never contacts Bitbucket.

In a client that renders MCP Apps, such as Claude Code in the Claude desktop app, Codex or VS Code, the
agent answers with the pull request itself, a list of pull requests or a diff,
right in the chat: [views in your agent](#views-in-your-agent).

[**MCP Reference**](reference/mcp-tools.md) lists every tool, which of them
write and which ask, and every resource and prompt.

Start it confined to the project the agent works in. Unconfined, it reaches every
repository your token can read, and an agent misled by what it reads can copy a
file from one of them into a pull request others read:

```bash
bb ai mcp serve --project PLAT
```

Wire it into a client by giving it that command. With no credential in the
entry, it uses the one `bb auth login` stored; for a token of the agent's own,
name a configuration file it logged in to, which keeps the secret out of the
client's file:

```json
{
  "mcpServers": {
    "bitbucket": {
      "command": "bb",
      "args": ["ai", "mcp", "serve", "--project", "PLAT"],
      "env": { "BB_CONFIG_PATH": "/home/alice/.config/bb/agent.yaml" }
    }
  }
}
```

[Set Up the MCP Server in Your Client](how-to/mcp-clients.md) has the entry for
Claude Code, Claude Desktop, Cursor and VS Code, and how to make that file.

The server offers only the tools that read until you let it write. Five flags decide
what it can reach:

| Flag | Effect |
|---|---|
| `--allow-writes` | Expose the tools that change Bitbucket too: create and update pull requests, comment, merge, tag. `mcp_allow_writes: true` in your configuration file does the same |
| `--project`, `--repo` | Confine the server to one project or repository; calls aimed elsewhere are refused |
| `--audit-file` | Append a JSON Lines record per tool call, to a path or to `stderr` |
| `--ai-disclosure=false` | Leave out the line saying an AI agent wrote a comment, description or tag message. The server then offers no tool that publishes such text under your name at once. `mcp_ai_disclosure: false` in your configuration file does the same |

The strongest limit is not a flag: a read-only personal access token in
`BITBUCKET_TOKEN` makes every write fail at the server regardless of which tools
are exposed. [MCP Server Governance](advanced/mcp-governance.md)
covers scoping, token restriction and mandating an audit trail by policy.

### Tools and views

The server gives an agent two kinds of thing, for different readers:

- **Tools** answer the agent. Each returns data the model reads: a pull
  request, a diff, a file, the result of a comment or a merge. They work in
  every client, a terminal agent included, and they are how an agent does its
  work, with you or on its own.
- **Views** are for you. The `show` tool puts what the agent found in front of
  you, drawn in the chat by a client that renders MCP Apps. Its answer tells the
  agent only what it showed; the agent reads with the other tools.

| You want | The agent |
|---|---|
| An answer, a summary or a change made | Uses the tools and answers in words |
| A pull request in front of you, kept current as builds finish and reviews arrive | Shows its card |
| To see what needs your attention | Shows a list of pull requests |
| To review changes you have not checked out | Shows the diff |
| A pull request opened | Creates it with `create_pull_request`, filling in what you left to it |
| A say in a pull request's description or reviewers before it exists | Shows the form |
| Work done on its own: a scheduled, background or batch task | Uses the tools, and shows nothing |

The server tells agents the same: `show` is for a person who is there to see
it, once an answer is ready, and never for an agent working on its own. A pull
request you ask for is opened; the form is for when you want a say in it first.

A button in a view is not a link into Bitbucket but a call of the tools the
agent uses, through your client: **Reply** calls `add_pr_comment`, which adds the
reply to your review, **Approve** calls `prepare_pr_review`, which links to that
review in Bitbucket for you to publish, **Create** calls `create_pull_request`. [How views work](advanced/mcp-governance.md#views-stay-inside-the-mcp-server)
shows the whole path. A client may not pass those calls on, and
[what a view does then](#when-your-client-does-less) is its own section.

### Views in your agent

Ask about a pull request, and in a client that renders MCP Apps the answer comes
with the pull request itself, laid out as Bitbucket lays it out. There is
nothing to turn on: the model calls the `show` tool once it has found what you
asked about. A terminal client, such as Claude Code, shows the plain answer, and
`--exclude show` turns views off.

![A pull request card: its title, author and branches, who requested changes, a failed and a running build, a required build missing, two open tasks, and how many approvals and builds passed](assets/views/card-light.webp#only-light)
![A pull request card: its title, author and branches, who requested changes, a failed and a running build, a required build missing, two open tasks, and how many approvals and builds passed](assets/views/card-dark.webp#only-dark)

The card puts what asks something of someone on one line: who requested
changes, a conflict, failed and running builds, required builds that have not
run, open tasks. The counts under it are Bitbucket's, however many reviewers and
builds there are. **Overview** opens the rest, fullscreen where the client has
it and opened out in place where it does not: the description as Bitbucket
formats it, and under it the activity as Bitbucket's overview lists it, newest
first: who approved or requested changes, pushed or merged, and every comment,
one on a line with the lines of the diff it is on. Beside them are the
reviewers by their decision, the builds the target branch requires before it
merges, and every build by its state. Reply to a comment, or comment on the pull
request, where it is; the count of open tasks opens the overview at them.
**Approve** and **Request changes**, in the overview and over the diff, say where
your review waits and link to it: you publish it in Bitbucket with **Finish
review**. A comment or reply you send from a view goes into that review, which
only you see until then.

![A pull request's overview: its description and activity, a comment on a line shown among the lines of the diff it is on, beside Approve and Request changes, the reviewers by decision and the builds by state](assets/views/overview-light.webp#only-light)
![A pull request's overview: its description and activity, a comment on a line shown among the lines of the diff it is on, beside Approve and Request changes, the reviewers by decision and the builds by state](assets/views/overview-dark.webp#only-dark)

A list flags only what needs attention in each pull request: a request for
changes, a draft, failed builds. A row opens its card in the same view.
Fullscreen adds Bitbucket's dashboard columns and filters, and asks for the
pull requests in another state or role.

![A list of six pull requests: two with changes requested and a failed build, one declined, one merged, one a draft](assets/views/list-light.webp#only-light)
![A list of six pull requests: two with changes requested and a failed build, one declined, one merged, one a draft](assets/views/list-dark.webp#only-dark)

**Diff** opens the pull request's diff as Bitbucket's diff page has it: the
file tree, and beside it one file at a time, the code highlighted and each
comment on the line Bitbucket draws it on, a resolved one folded to a line.
Select lines to add them to the chat, to ask about them, or to comment on them.
A file too large to carry is named, with a link to its diff in Bitbucket.
**Back** returns to where you were.

![A pull request's diff: the file tree with each file's open comments counted, beside one file's highlighted changes, a task on the line it was written on and a resolved thread folded to a line](assets/views/diff-light.webp#only-light)
![A pull request's diff: the file tree with each file's open comments counted, beside one file's highlighted changes, a task on the line it was written on and a resolved thread folded to a line](assets/views/diff-dark.webp#only-dark)

Ask for a pull request to be opened and the agent opens it. Be particular about
its description or reviewers, or ask to see the draft first, and it hands you
the draft as a form that works like Bitbucket's create page: the branches,
picked from the repository's and swapped with one click; the title and
description it wrote; the reviewers it suggests, with the default reviewers and
code owners filled in as Bitbucket fills them in, and offered back if you remove
them. Find more reviewers by name, and create it, or create it as a draft;
nothing is created until you do. An existing pull request's title, description
and draft state are edited the same way.

![A pull request form: the source and destination branches with a swap button, the title and the description the agent drafted, two reviewers with their avatars, and Create and Create as draft](assets/views/form-light.webp#only-light)
![A pull request form: the source and destination branches with a swap button, the title and the description the agent drafted, two reviewers with their avatars, and Create and Create as draft](assets/views/form-dark.webp#only-dark)

- A view carries what it draws. It renders again when you come back to the
  conversation, even without bb running, and it says when it was read.
- While a view is on screen, it keeps itself current, where your client lets it:
  a build that finishes or a new comment appears in place, and the model is told.
  It asks bb every 15 seconds while a build runs, less often the longer nothing
  changes, and not at all off screen. A changed diff is offered rather than
  swapped in while you read it. `--exclude refresh_view` keeps views as they were
  drawn.
- A count is Bitbucket's count of the whole, and a view that lists fewer says
  so. A failed build or a request for changes is never behind a click.
- Code is highlighted as far as bb gets before a deadline, and the rest drawn
  plain. Of a Svelte, ERB, PHTML, Go HTML or Jinja template only the markup is
  highlighted: the lexers for the code inside cannot be stopped midway, and a
  crafted file keeps one busy for seconds. `--highlight-templates` highlights
  that code too, and no view waits for it.
- A link opens in Bitbucket, in your browser, through the client; a client that
  will not open links shows you the address to copy. An `http` link shows you
  its address to copy as well, because some clients answer that they opened
  an `http` address and open nothing. A button, such as
  **Reply** or **Approve**, calls a tool, as the agent does.
- Clients differ in what they let a view do, as
  [When your client does less](#when-your-client-does-less) sets out.
- bb reads everything a view shows, avatars included, with its own credentials:
  the client never contacts Bitbucket.

### When your client does less

MCP Apps, the standard bb's views are drawn with, lets a client do several things
for a view: pass on what it draws, pass its tool calls to bb, go fullscreen, open
links, and hand what the view says to the agent. Clients differ in which of these
they do, and bb's server cannot tell, because a client answers that to the view
and not to the server. So each view goes by what your client declares, says what
it cannot do there, and leads you to what works. A view never offers what the
server itself leaves out: on a read-only server there is no **Add a comment**,
whatever the client does.

Ask the agent what your app can do with views, and `check_views`
[measures what your client does](troubleshooting.md#a-view-or-a-tool-does-not-work).

#### A client that passes a view no tool calls

Tool calls are how a view reads itself again and acts. Without them:

- **It stays as it was drawn.** It says when it was read and that it does not
  update in this client. Ask the agent to show it again to bring it up to date.
  With a build running or auto-merge on, it also says that may have finished,
  beside **Open in Bitbucket**.
- **Its buttons open Bitbucket.** **Diff**, **Overview**, a comment's file,
  **Approve**, **Request changes**, **Add a comment**, **Reply** and **Comment** on
  selected lines each open the same place there, and one line under the view
  says why.
- **A list shows one state and role,** and says which. Ask the agent for another.

![A pull request card in a client that passes a view no tool calls: a note that the running build may have finished, Overview beside Diff and Open in Bitbucket, the time it was read with "does not update in this client", and a line saying that these open Bitbucket](assets/views/card-no-calls-light.webp#only-light)
![A pull request card in a client that passes a view no tool calls: a note that the running build may have finished, Overview beside Diff and Open in Bitbucket, the time it was read with "does not update in this client", and a line saying that these open Bitbucket](assets/views/card-no-calls-dark.webp#only-dark)

#### A pull request form that cannot submit

In the same clients a form says at its top that it cannot be submitted, before
you write in it. The branches and reviewers show as the agent drafted them. The
title, description and draft flag are yours to change, and you can take a
reviewer off or add back the default reviewers and code owners. One button hands
the form to the conversation, by the surest way your client has:

| Your client takes | The button | What happens |
|---|---|---|
| A message in your name | **Send to the conversation** | The form arrives as your message, and the agent creates the pull request. Some clients put it in your message box for you to send |
| Only context for the agent | **Add to chat context** | The form goes into the view's context, and you ask in the conversation to go on from it |
| Neither | **Show as text** | The form appears as selected text, for you to paste into the conversation |

A way your client refuses falls through to the next, so what you wrote is not
lost. **Open Bitbucket's create page** opens with the same branches. That page
takes nothing else from its address, so your title, description and reviewers
stay in the form. A client may declare tool calls and fail them: where **Create**
or **Save** fails, the form offers the same ways beside the error.

![A pull request form in a client that passes a view no tool calls: a notice at its top that it cannot be submitted, the branches and reviewers as the agent drafted them, and Send to the conversation beside Open Bitbucket's create page](assets/views/form-no-calls-light.webp#only-light)
![A pull request form in a client that passes a view no tool calls: a notice at its top that it cannot be submitted, the branches and reviewers as the agent drafted them, and Send to the conversation beside Open Bitbucket's create page](assets/views/form-no-calls-dark.webp#only-dark)

#### Other differences

| Your client | What a view does |
|---|---|
| Passes `show`'s answer on without what the view draws | Reads it with a tool call of its own, and where it cannot, says so: ask for it in the conversation instead |
| Has no fullscreen | Opens the overview and each file in place, and grows a step at a time |
| Lists fullscreen and refuses a view's request | **Expand** opens in place, and the view does not ask again |
| Grants fullscreen | The button reads **Full screen** from then on, and **Exit full screen** leaves it |
| Opens fullscreen with a control of its own | Draws its full page there, and leaves closing it to that control |
| Takes context for the agent | **Add to chat context** says the lines were added, and not that the agent read them: name them when you ask, or use **Ask about this**, which puts them in a message: your client sends it, or leaves it in your message box for you to send |
| Takes no context for the agent | Offers no **Add to chat context** |
| Takes no messages | Offers no **Ask about this** |
| Opens no links, or refuses one | Shows you the address to copy |
| Answers that it opened an `http` link | Shows you the address to copy as well, since a client can answer so and open nothing |
| Caps a view's height | Scrolls inside its frame, with a scrollbar |
| Keeps a page for a whole session | Says of a view from another version of bb to ask for it again, and if that message comes back, to start a new conversation |

### What a tool returns

A tool answers as if the client had nothing but MCP: no file system, no shell
and no `bb`. What a model needs comes back as text or as an image, converted on
the server, and never as a command to run, a path to open or a link to follow
([ADR-094](adr/094-mcp-tools-pass-content-to-the-model-in-a-format-it-can-ingest.md)).
`get_file_content` shows what that means for a file:

| The file | What comes back |
|---|---|
| Text | A window of numbered lines; `start_line` and `line_count` choose it, and each answer gives the `start_line` of the next |
| Word, PowerPoint, Excel | The text extracted from it, in the same windows: paragraphs and table rows, slides in order with their notes, sheets row by row |
| Zip, jar, tar, tar.gz, tar.bz2 | A listing of its entries, in the same windows |
| PNG, JPEG, GIF, WebP, BMP, TIFF | The image, or a TIFF's first page: as a PNG or JPEG when clients do not take its format, turned upright when its metadata says it was stored turned, and scaled down when it is larger than clients take, with a note saying which |
| Audio, video | The file itself beside a description when it is small, and the description alone when not |
| PDF, anything else | A description of its type and size, with its page in Bitbucket for a person to open |

## Driving the CLI directly

An agent that runs commands should pass `--json` and read the envelope rather
than the human output, and consult `--describe` for a command's schema before
guessing at flags. [Machine Mode and Diagnostics](advanced/machine-mode-diagnostics.md)
has the envelope, the error kinds and the exit codes.

## Installing the skill

The skill is a `SKILL.md` that teaches a shell-driving agent the command
surface: target resolution, the flags that matter, and the shapes commands
return. `bb` carries it embedded, so installing it needs no network and no
checkout of this repository:

```bash
bb ai skill install
```

That writes `.agents/skills/bb/SKILL.md`, which most agents read, and
`.claude/skills/bb/SKILL.md`, which Claude Code reads instead, alongside the
project. `--global` writes both under your home directory instead, for every
project of yours. `bb ai skill remove` deletes the files it wrote.

Scoop installs the skill with `--global` when it installs `bb`, and removes it
with `bb`. Homebrew and the `.deb` and `.rpm` packages only remind you to run
the command. They install for every user of the machine, and no one place
reaches every user's agents: the agents that read skills machine-wide each read
a directory of their own.

Where an agent reads a directory of its own, print the skill and redirect it
there; Cline, for one, reads `~/.cline/skills`:

```bash
mkdir -p ~/.cline/skills/bb
bb ai skill show > ~/.cline/skills/bb/SKILL.md
```

**Re-run `bb ai skill install` after upgrading `bb`.** Both subcommands print the
copy compiled into the binary you just ran, so the skill and the command surface
cannot disagree, and `bb doctor` reports an installed copy that an earlier `bb`
wrote. The same skill is published through the open agent skills
ecosystem for machines where `bb` is not installed yet, but that copy is a
snapshot taken at release time and can describe a different version
([ADR-040](adr/040-agent-skill-distribution-static-npx-and-dynamic-cli.md)):

```bash
npx skills add vriesdemichael/bitbucket-data-center-cli
```

## The Claude Code plugin

In Claude Code, one plugin installs the skill and the MCP server together. Run
these in a terminal, with `bb` installed and logged in:

```bash
claude plugin marketplace add https://github.com/vriesdemichael/bitbucket-data-center-cli.git#main --sparse .claude-plugin plugins
claude plugin install bb@bb
```

The first command adds this repository as a plugin marketplace named `bb`.
`#main` follows the branch that holds the newest release, so the skill the
plugin carries describes the `bb` you can install. `--sparse` checks out only
the two folders the plugin needs instead of the whole repository. The second
command installs the plugin, and `claude plugin details bb@bb` lists what it
brought: the skill `bb` and the MCP server `bb`.

The server runs `bb ai mcp serve` with your own `bb auth login`, read-only
unless your configuration file sets `mcp_allow_writes: true`. The plugin has
one setting, `config_path`, for a login of the server's own: the full path of a
bb configuration file that you logged in to with `BB_CONFIG_PATH`, as
[A token for the agent](how-to/mcp-clients.md#a-token-for-the-agent) shows.
Pass it when you install, with `--config config_path=<path>`, or later with
`/plugin configure bb@bb` in Claude Code.

The plugin has no version, so it changes when `main` does, at a release.
Claude Code does not update a marketplace like this one on its own:
`claude plugin marketplace update bb` fetches the newest release's plugin.

**Which way to install the skill:**

- **In Claude Code**, use the plugin. Do not also run `bb ai skill install`
  there, because Claude Code would then read the same skill twice.
- **In other agents**, use `bb ai skill install` when `bb` is installed: its
  copy cannot be older than the binary.
- **Before `bb` is installed**, use `npx skills add`.

## llms.txt

[`llms.txt`](llms.txt) is a setup guide written for an agent to work through in
order: install, authenticate, then enable either the skill or the MCP server. It
ends with the machine output contract and links onward. It is not a summary of
the product or a substitute for the command reference.

Point an agent at it when the task is getting `bb` working. Once `bb` runs, the
agent's sources are the skill or the MCP tool catalogue for what to call,
`--help` and `--describe` for the exact surface, and these pages for behaviour.

- Published `llms.txt`: [llms.txt](llms.txt)
- Versioned docs home: [Home](index.md)
- Installation and Quickstart: [Installation and Quickstart](installation-and-quickstart.md)
- Command Reference: [All Commands](reference/commands/index.md)
- Machine-readable schemas: [JSON Schemas](reference/schemas.md)
- AI skill for agents: [SKILL.md on GitHub](https://github.com/vriesdemichael/bitbucket-data-center-cli/blob/main/skills/bb/SKILL.md)

## Which source answers which question

| Question | Source |
|---|---|
| How do I get `bb` working at all? | `llms.txt` |
| What can I call, and how do I drive it? | The skill, or `bb ai mcp tools` |
| What exactly does this command take? | `bb <command> --help`, and [All Commands](reference/commands/index.md) |
| What shape does it return? | `bb <command> --describe`, and [JSON Schemas](reference/schemas.md) |
| Why does it behave that way? | [Advanced Topics](advanced/index.md) and the [ADRs](adr/index.md) |
| It failed and I need to know why | [Troubleshooting](troubleshooting.md), and [Machine Mode and Diagnostics](advanced/machine-mode-diagnostics.md) |