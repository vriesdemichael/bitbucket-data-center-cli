# Compatibility Between Releases

What an upgrade of `bb` may change, and how a change that breaks something
reaches you before it does.

## What only a major release changes

A minor or a patch release never breaks any of these. A major release may, and
its release notes open with what changes for you.

- Commands: their names and their place in the command tree.
- Flags and arguments: their names, what they mean, and the values they accept.
- Exit codes and error kinds, as [Machine Mode and Diagnostics](machine-mode-diagnostics.md#error-kinds-and-exit-codes) lists them.
- The `--json` and `--yaml` document: its envelope and each command's fields.
  Adding a field is not a breaking change. Removing or renaming a field, changing
  its type, or changing whether it can be null is.
- Configuration file keys, environment variables and policy keys.
- The MCP server's tool names and their arguments.

A bug fix that would make a working command line fail waits for a major release
as well.

## What any release may change

- Output meant for people: text printed without `--json` or `--yaml`, help, and
  the wording of warnings and errors.
- Additions: new commands, flags, fields, MCP tools and arguments.
- What an MCP tool returns. Each tool declares the shape of its result in its
  output schema, which the MCP client reads when it connects
  ([ADR-064](../adr/064-machine-output-carries-no-contract-version.md)).
- A form that leaves a security hole open. A minor release may remove it at once,
  and its release notes say plainly what stopped working.

## How a breaking change reaches you

Most breaking changes start as a deprecation. The old form keeps working, and
each time you use it, `bb` writes a warning to stderr that names what to use
instead and the date after which a major release may remove it. The old form
keeps working for at least three months after the first release that warned
about it, and until the first major release after that. stdout does not change,
so a `--json` document is the same with or without the warning.

When a major release removes a form, using the form fails with exit code `2` and
an error that names what replaced it.

A refactor of a whole area, such as a reorganised command tree, lands in one
major release without a deprecation first, so that `bb` never offers two ways to
do the same thing. The release notes of that major open with a table from each
old form to its replacement, and each old form fails with an error that names
its replacement.

[ADR-084](../adr/084-a-removed-flag-warns-for-one-major.md) holds the rule and
its exceptions.

## In a pipeline

- Pin the version you install, as [Install from release artifacts](../installation-and-quickstart.md#install-from-release-artifacts)
  shows, and move the pin on purpose. Fixes, security fixes included, ship only
  in the newest release, so do not let the pin fall far behind.
- Set `BB_FAIL_ON_DEPRECATION=1` in the job. When you move the pin to a release
  that deprecates a form the job uses, the job then fails at once and the error
  names the new form, instead of a warning scrolling past in a log.
- Before you move the pin across a major release, read the start of its release
  notes.
