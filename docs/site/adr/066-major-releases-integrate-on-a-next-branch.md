---
search:
  boost: 0.3
---

# ADR-066: Changes gather on next, and only main releases

`next` is a permanent branch and the repository's default branch. A change that is ready to ship gathers there through a pull request, whatever version it would cut: features, fixes, security fixes and Dependabot's updates alike. `main` moves only when `next` is promoted onto it, and only `main` releases. The release workflow triggers on a push to `main` and on nothing else, so `next` collects conventional commits and tags nothing. Every releasing commit that reaches `main` cuts a version (ADR-033), so a run of fixes and features on `next` becomes one release. A fix ships in bb's next release; no earlier release is patched.

`next` is always ready to promote: what merges there ships within a week. Promote soon after a fix for a reported problem or a security fix lands, and otherwise when what has gathered is worth a release. Work that will not be ready to ship within that week, such as a large feature or a breaking change, is pooled on a `feature/<name>` branch first. CI runs on pull requests into such a branch and on pushes to it, and the branch reaches `next` by pull request once its work can ship. A breaking change reaches `next` only when its major will be promoted within the week, so it never holds back the fixes that land after it.

A promotion is a fast-forward push of `next` to `main`, made by an administrator after `task release:promote:check`, never a pull request. The ruleset on `main` requires a pull request, which an administrator's push bypasses, so the release workflow refuses to release a commit that reached `main` without one unless `CI Complete` succeeded on it, and the check asks the same before the push. The push sends the local `next`, so the check first refuses one that is not `origin/next`. `main` takes no commit that `next` lacks, so the push is always a fast-forward and neither branch is rewritten.

One ruleset covers `next` and `main` by name, requiring a pull request, a passing `CI Complete` and linear history. It names `main` rather than targeting the default branch, because the default branch is `next` and a ruleset aimed at it would leave `main` unprotected. CI runs in full on `next`, `main` and `feature/*` branches, live suite included.

Whether a change is breaking decides the version a promotion cuts, so mark it. A change is breaking when it would fail a command line that works today: it alters an exit code, an error kind, a flag's meaning or the shape of parsed output, or it rejects an invocation that succeeded, even as a bug fix. Two kinds of change are not breaking. Restoring behaviour that an accepted record or a shipped release note already specified is a fix, because the promise was made at that release. Closing a security hole may ship in a minor, with release notes saying plainly what stopped working (ADR-084): held for the next major, the hole stays open until then.

Open a pull request against `next`, which GitHub proposes by default, or against the `feature/*` branch the work is pooled on. Never merge one into `main`; retarget it to `next`. Do not base a pull request on any other branch: CI does not run on it, so it merges having proven nothing. Do not add a release trigger to `next` or tag from it; the branch releasing nothing looks like an omission and is the mechanism. When adding a branch to CI's triggers, add it to both the pull request and the push list, or either the pull request or the merged result goes unverified.

## Not chosen

- **Release on every merge**: Each release costs a release note, a package-manager update and an update prompt for everyone who has bb installed. A week of work makes a release worth reading about; a single commit rarely does.
- **Keep `main` as the default branch**: Pull requests and Dependabot's security updates then target `main` unless something moves them, which took a workflow holding a GitHub App's key and a CI job that refused every pull request into `main`.
- **Promote by pull request**: `main` allows only rebase-merge, which replays every commit with a new SHA while `next` keeps the originals, leaving two copies of one history.
- **Release each breaking change as its own major**: Honest under semver, but anyone with a script would cross several majors in a few months, each with its own migration note, and the number would stop meaning anything.
- **Keep the work on main behind flags or compatibility shims**: Moves the batching problem into the code, where it is permanent. A shim outlives the migration it was written for, and the CLI would carry both behaviours indefinitely.
- **Let next release prereleases so the work can be tried early**: The Sigstore certificate identity is pinned in every shipped binary to the release workflow on `main`, so a release cut from another branch would fail verification for anyone who has bb installed. The live suite at full command reach is the gate instead.
- **Give next a lighter CI configuration to keep iteration fast**: Defers the cost to the promotion, where the whole batch fails at once and the failure is hardest to attribute.
