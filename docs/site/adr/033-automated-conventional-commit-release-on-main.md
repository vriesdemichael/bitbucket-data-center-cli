---
search:
  boost: 0.3
---

# ADR-033: Automated Conventional Commit release on main

A push to `main` runs `.github/workflows/release.yml`, which reads the commits since the last release tag and cuts a release when one of them calls for it. A breaking change, marked by `!` or a `BREAKING CHANGE:` footer, cuts a major; `feat` cuts a minor; `fix`, `perf` and `revert` cut a patch. Every other type cuts no release, and its commits ship with the next one that does. That reading lives in `tools/conventionalcommits`, and the version, the release notes and the deprecation check read the same package, so none of them can disagree about what breaks.

The workflow builds every artifact through `release-artifacts.yml`, which CI also runs on every pull request, so a release builds nothing a pull request has not. It signs the archives, packages, SBOMs and checksum manifest with keyless Sigstore bundles, and publishes the release with notes generated from the commits, under the hand-written introduction in `docs/release-notes/<version>.md`. A run can be repeated: a tag already on the commit is kept and an existing release is updated, and a version that another run tagged on a different commit stops this one.

Every release has that introduction, and `task release:promote:check` refuses a promotion whose release lacks one. It is written for people: a few short paragraphs on what changed for them and why it matters, with a snippet only where one explains a change better than words. It need not be complete or technically exact. The generated notes below it are the complete account and the reference docs the exact one, and the introduction is what a person, or the agent they ask what changed for them, reads first.

Releases run from `refs/heads/main` only, because `bb update` verifies the signed checksum manifest against the identity of this workflow on `main`. Only the jobs that sign or attest may mint that identity's token; the docs and the package-manager updates run in jobs that cannot. A manual run with a version is the override, for a backfill or a release candidate. A version with a suffix is a prerelease: GitHub marks it so, `bb update` does not offer it, and the docs and package managers are left alone.

Type a commit by what a user of bb sees. A change no user can observe, to tooling, CI, tests or documentation, is `ci`, `chore`, `test`, `refactor` or `docs`, and cuts no release. Do not make those types cut one: a version number that moves for nothing tells its reader nothing.

## Not chosen

- **Release only by a manual run**: Adds a step after every merge, and release timing comes to depend on someone remembering it.
- **External release tooling, such as release-please**: Harder to debug and less predictable than a workflow this repository owns.