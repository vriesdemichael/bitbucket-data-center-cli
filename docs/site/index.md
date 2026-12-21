---
hide:
  - toc
---

<section class="bb-hero">
	<p class="bb-eyebrow">Bitbucket Data Center</p>
	<h1>The operational CLI for Bitbucket Data Center.</h1>
	<p class="bb-lead">
		<code>bb</code> gives Bitbucket Data Center teams a safer command line:
		machine-readable output, dry-run planning, repository-aware ergonomics, and behavior validated against a real server.
	</p>
	<div class="bb-actions">
		<a class="md-button md-button--primary" href="installation-and-quickstart/">Get Started</a>
		<a class="md-button" href="reference/commands/">Browse Commands</a>
		<a class="md-button" href="advanced/">See Advanced Topics</a>
	</div>
</section>

!!! warning "Data Center only — Bitbucket Cloud is not supported"

    `bb` talks to the Bitbucket Data Center REST API. Bitbucket Cloud
    (bitbucket.org) is a different API, and no `bb` command will work against
    it. If your repositories live on bitbucket.org, this is not your CLI.

<section class="bb-grid bb-grid-3">
	<article class="bb-card bb-card-accent">
		<p class="bb-card-kicker">Operational Safety</p>
		<h2>Plan server changes before you apply them</h2>
		<p>Dry-run planning reduces the usual risk of shelling directly into enterprise Bitbucket instances.</p>
	</article>
	<article class="bb-card">
		<p class="bb-card-kicker">Automation Contract</p>
		<h2>Stable output for CI, tooling, and agents</h2>
		<p>The CLI wraps every <code>--json</code> payload in the same small envelope, so scripts, pipelines and LLM agents are not parsing human prose.</p>
	</article>
	<article class="bb-card">
		<p class="bb-card-kicker">Live-Tested</p>
		<h2>Validated against real Bitbucket behavior</h2>
		<p>Command workflows are validated against Bitbucket Data Center APIs, which keeps the docs and the binary grounded in real platform behavior.</p>
	</article>
</section>

<section class="bb-card bb-link-card bb-showcase">
	<div>
		<p class="bb-card-kicker">In your agent</p>
		<h2><a href="ai-and-llms/#views-in-your-agent">See the pull request, not a description of it</a></h2>
		<p>Ask an agent about a pull request, and in a client that renders MCP Apps, such as Claude Code in the Claude desktop app, Codex or VS Code, the MCP server <code>bb</code> ships answers with the pull request itself, right in the chat. Lists of pull requests and diffs too.</p>
	</div>
	<div>
		<img src="assets/views/card-light.webp#only-light" alt="A pull request card in the chat: its title, author and branches, who requested changes, a failed and a running build, a required build missing, two open tasks, and how many approvals and builds passed">
		<img src="assets/views/card-dark.webp#only-dark" alt="A pull request card in the chat: its title, author and branches, who requested changes, a failed and a running build, a required build missing, two open tasks, and how many approvals and builds passed">
	</div>
</section>

## Start here

<section class="bb-grid bb-grid-2">
	<article class="bb-card bb-link-card">
		<p class="bb-card-kicker">Install</p>
		<h2><a href="installation-and-quickstart/">Installation and Quickstart</a></h2>
		<p>Download a release, verify checksums, install <code>bb</code>, authenticate with a PAT, and run the first useful commands.</p>
	</article>
	<article class="bb-card bb-link-card">
		<p class="bb-card-kicker">Cheatsheet</p>
		<h2><a href="cheatsheet/">Developer Cheatsheet &amp; Cookbook</a></h2>
		<p>Scannable reference tables, daily pull request loops, git authentication, and shell autocompletion recipes.</p>
	</article>
	<article class="bb-card bb-link-card">
		<p class="bb-card-kicker">Operate</p>
		<h2><a href="basic-usage/">Basic Usage</a></h2>
		<p>Learn the command discovery pattern, repository inference rules, dry-run behavior, and the JSON machine contract.</p>
	</article>
	<article class="bb-card bb-link-card">
		<p class="bb-card-kicker">Reference</p>
		<h2><a href="reference/commands/">All Commands</a></h2>
		<p>Use the generated command tree as the exact public surface area for every command, argument, and flag.</p>
	</article>
	<article class="bb-card bb-link-card">
		<p class="bb-card-kicker">Automate</p>
		<h2><a href="advanced/">Advanced Topics</a></h2>
		<p>Dive into repository discovery, dry-run semantics, and diagnostics for higher-trust automation.</p>
	</article>
	<article class="bb-card bb-link-card">
		<p class="bb-card-kicker">Stuck</p>
		<h2><a href="troubleshooting/">Troubleshooting</a></h2>
		<p>Paste the message you got. Start with <code>bb doctor</code>, which reads every configuration file and needs no host.</p>
	</article>
	<article class="bb-card bb-link-card">
		<p class="bb-card-kicker">Translate</p>
		<h2><a href="gh-parity/">Coming from <code>gh</code></a></h2>
		<p>The command each <code>gh</code> one maps to, where the spelling differs, and the few places there is no counterpart.</p>
	</article>
</section>

## What this docs site contains

<section class="bb-grid bb-grid-2">
	<article class="bb-panel">
		<h2>Operator-facing guidance</h2>
		<ul>
			<li><a href="installation-and-quickstart/">Installation and Quickstart</a></li>
			<li><a href="cheatsheet/">Developer Cheatsheet &amp; Cookbook</a></li>
			<li><a href="basic-usage/">Basic Usage</a></li>
			<li><a href="troubleshooting/">Troubleshooting</a></li>
			<li><a href="gh-parity/">Coming from <code>gh</code></a></li>
			<li><a href="advanced/">Advanced Topics</a></li>
			<li><a href="reference/schemas/">JSON Schemas</a></li>
		</ul>
	</article>
	<article class="bb-panel">
		<h2>Source-of-truth generated reference</h2>
		<ul>
			<li><a href="reference/overview/">Command Reference Overview</a></li>
			<li><a href="reference/commands/">Complete CLI command reference</a></li>
			<li><a href="ai-and-llms/">AI and llms.txt guide</a></li>
			<li><a href="adr/">Architecture decision records</a></li>
			<li><a href="changelog/">Release changelog</a></li>
		</ul>
	</article>
</section>

## Documentation model

- Command and ADR pages are generated from source-of-truth code and decision records.
- JSON schemas are exported from the Go source, and `--describe` answers from the binary itself.
- The hand-written docs focus on usage patterns, safety contracts, and operator workflows around the CLI.
