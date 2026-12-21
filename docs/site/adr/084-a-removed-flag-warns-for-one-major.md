---
search:
  boost: 0.3
---

# ADR-084: A deprecated form keeps working for three months and until a major release

A flag, a command, an MCP tool argument, a machine-output field, or an accepted value for any of them keeps working for at least three months after the first release that warned about it. The first major release after those three months removes it. Both conditions hold together. A major on its own promises nothing when two majors can ship in the same week, and a duration on its own would let a minor release break a script.

While the old form keeps working, help, completion and the documentation show only the new form. Where a schema has to list the old form so that it is still accepted, the schema describes it as deprecated. The warning goes to stderr, never stdout, so a `--json` consumer sees it without its document changing. It is emitted once per invocation, and it names the date after which a major release may remove the form. Only what a caller passes or invokes can be warned about. bb cannot tell that a consumer read a field, so a deprecated output field or value is announced in the release notes and in its schema description instead, and its removal waits just as long. Not every deprecation has a replacement. When a form is removed rather than replaced, its warning says in prose what to do instead, because "deprecated" on its own leaves the reader nowhere to go.

In the major that removes a form, bb still recognises it: passing it fails with a validation error that names what replaced it, and it keeps failing that way. A script or an agent that still uses the old form then learns from the error what to use instead.

Four kinds of change skip the warning period:

- A change that closes a security hole removes the old form at once, because a warning period on that is an attack window.
- A form that never reached a release is deleted, not deprecated, because nobody can be depending on it.
- A change to a document's shape that cannot carry the old form beside the new one, as with the dry-run preview (ADR-096) and the `--describe` description (ADR-097), lands in a major. A document holding both shapes would keep the ambiguity the change removes.
- A refactor of a whole area, such as a reorganised command tree or a new model of how something works, lands in one major. Keeping the old structure working beside the new one would give bb two interfaces for the same thing, and both would turn up in examples, answers and agents' habits for as long as they both worked. The refactor is pooled on a `feature/*` branch (ADR-066) so that people adapt once, and every old form it removes fails with the error described above. Renaming one form, or a few, is not a refactor: those coexist with a warning.

The preamble of a major release (ADR-033) opens with what changes for people. When the major only removes deprecated forms, it says first that anyone who has not seen a deprecation warning has nothing to change. When it lands a refactor, it opens with a table from each old form to its replacement.

Deprecations and removals are registered in `internal/deprecation`, with the release that first warned and its date. One list feeds the runtime warning, the error for a removed form, a CI annotation on `next`, and `release:promote:check`, so they cannot disagree about what is outstanding. None of them fails a build: keeping a deprecated form past its major is a decision, not a mistake, and a gate that went red over it would fail every unrelated pull request until someone acted, which is how a team learns to ignore a red build. A pipeline that would rather fail on the day a form is deprecated than on the day it is removed sets `BB_FAIL_ON_DEPRECATION`, which turns each warning into a validation error.

When removing a flag, a command or a payload field, keep it working and hidden, register an `Entry` for it in `internal/deprecation` naming the release that starts warning, the day the change merges, and what to do instead, and emit the warning from the command, all in the same change that adds the replacement. A warning written beside the registry rather than from it is a deprecation the reports cannot see. A commit that only deprecates is a `feat`, not a breaking change, because nothing that worked stops working. The removal is the breaking commit. It sets `RemovedIn` on the entry and keeps the flag declared and hidden, rather than deleting either, and the root command then fails any invocation that passes it. Do not add a deprecation for something that has never been released.

A deprecation rarely matters to someone typing bb by hand: the warning names the new form, and they type that next time. A removal hurts scripts and CI pipelines, agents that learned an older form, and installs that a package manager upgrades without asking. A pipeline cannot read release notes, so a line on stderr is the only channel that reaches it (ADR-003); without one, a removed flag reaches it as an exit code and nothing else. Three months lets a pipeline that runs weekly show the warning many times and gives someone time to plan the change, whatever the release pace is. ADR-064 puts all compatibility on the major number, so the major still marks the day something stops working.

## Not chosen

- **Keep removed forms working indefinitely**: The compatibility shim outlives the migration it was written for, and the CLI carries both behaviours forever. ADR-066 rejected the same idea for the same reason.
- **One major, however soon it ships**: When majors can ship days apart, a warning period of one major can last a day.
- **A duration on its own**: A minor release could then break a script, and the major number would no longer tell anyone when to check.
- **Keep a refactor's old structure working through a warning period**: Both structures would be in use, in examples and in agents' answers, for as long as the old one worked. Docker's two command trees show how long that confusion lasts.
- **An opt-in setting that previews a refactor before its major**: It is a second interface under another name.
