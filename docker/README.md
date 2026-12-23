# Local Bitbucket stack

Bitbucket Data Center instance used by the live integration suite.

## No licence key required

The instance is provisioned and licensed by the [Atlassian Plugin SDK](https://developer.atlassian.com/server/framework/atlassian-sdk/).
`atlas-run` resolves the product from Atlassian's public Maven repository and
installs a development licence itself — 3 hours, 12 users, reissued on every
start.

That means no `BITBUCKET_LICENSE_KEY`, no `.env` file and no Atlassian account.
The stack runs identically on a fork, on any contributor's machine, and in CI,
which is why the live suite runs on pull requests from forks as well.

A full live suite run takes about four minutes, so the 3-hour window only
matters for long local sessions, and the instance handles those itself.

### The instance stops itself before its licence runs out

Bitbucket keeps reporting `RUNNING` after the licence expires and only refuses
writes, so an expired instance fails the live suite in ways that look like
product bugs.

The container therefore stops itself when the licence is 2h58m old, two minutes
before it runs out. A stopped instance holds no memory, and `task test:live`
starts it again before it runs, with a new licence; `task stack:up` does the same
on its own.

`task test:live` also starts an instance again once it is 2h40m old, so a run it
starts has at least eighteen minutes before the stop, and a full run takes about
four. The live suite refuses a run started some other way from 2h45m. The
healthcheck reports an instance past 2h58m as `unhealthy` should it not have
stopped, and `task stack:restart` issues a fresh licence straight away.

CI never reaches the limit: each run creates the container from scratch.

## Usage

```bash
task stack:up        # start this checkout's instance and enable basic auth
task stack:status    # this instance, how long before it stops itself, every local instance
task stack:logs
task stack:down
task stack:reset     # tear down this instance and delete its Maven cache volume
task stack:prune     # take stopped instances down, deleting the cache of a gone worktree's
```

`task test:live` runs `task stack:up` first, so starting the stack by hand is
optional. In the main checkout the instance is served at `http://localhost:7990`
with admin credentials `admin` / `admin`.

### One instance per checkout

Each checkout has its own instance: its own compose project, container, Maven
cache volume and licence, so a restart or a fixture purge in one git worktree
leaves the others alone. The main checkout keeps `http://localhost:7990`. A
linked worktree gets ports Docker assigns, which change each time its instance
starts; `task stack:up` writes the current URL to `.tmp/bitbucket.env`, where the
live suite reads it.

A worktree's first start downloads about 360MB on top of what the image already
holds. `task stack:up` refuses to start a fifth running instance
(`BB_STACK_MAX`), since each is a Bitbucket JVM of about 6GB.

Before it starts, it takes down every other checkout's instance that has
stopped, so that only a running instance holds a Docker network. Each network
holds a subnet from Docker's address pools, and an instance stops itself in a
worktree nobody comes back to: left in place, enough of them exhaust the pools,
and Docker Desktop stops answering. A stopped instance keeps its Maven cache
volume and comes back from its checkout's next `task stack:up`; one whose
worktree is gone loses the cache as well.

A running instance is never touched, even when its worktree looks gone. A
checkout started from WSL records a `/mnt/c/...` path that Git Bash cannot see,
and the reverse, so a worktree that exists can look missing from the other
side. An instance whose worktree really is gone stops itself within three
hours, and is removed then.

### The Maven repository in CI

Building the image and starting the instance download about 850MB of Maven
artifacts. From an empty repository, that is about 1,300 requests to Maven
Central. Maven Central limits how many requests one address may make, and
GitHub's runners share their addresses with other jobs. When Maven Central
refuses a runner's address, Maven spends 30 seconds retrying each refused
request, so the build stops making progress.

So CI keeps the repository in the Actions cache. Before `task stack:up`, the
live suite's job and each client-test job restore it into
`harness/maven-seed`, and the image build copies that folder into its own Maven
repository before it downloads anything. The cache key is a hash of
`harness/Dockerfile` and `harness/start-bitbucket.sh`. After a change to
either file, a job that finds no entry for the new key starts from the newest
entry saved for an older one, and downloads only what that entry lacks, such
as a new release's product war. With no entry at all, it starts from an empty
repository. Either way, it then copies the running instance's repository out
and saves it under the new key for the jobs after it.

The image removes every product war but its own release's from the repository
it starts from, so the cache stays close to the size of one release. Smaller
artifacts that an older release or AMPS version needed stay in it.

From a full repository, the image builds and the instance starts without a
single request. `start-bitbucket.sh` skips an AMPS check that would otherwise
ask a dozen repositories for three Atlassian platform POMs on every start.
Those repositories, Maven Central among them, do not have the POMs.

In a checkout, `harness/maven-seed` holds only its `.gitignore`, so the image
downloads what it needs, as it does without a cache.

### An https address

Some clients open only https links: Claude will not open the http links in
bb's views. So the instance serves https as well, from a second connector with
a self-signed certificate for `localhost` made when the image is built. `task
stack:up` writes both addresses to `.tmp/bitbucket.env` and copies the
certificate out next to it:

```bash
BITBUCKET_URL=http://localhost:7990
BITBUCKET_TLS_URL=https://localhost:7443
BITBUCKET_TLS_CA_FILE=/path/to/checkout/.tmp/bitbucket-tls.crt
```

Give bb the https URL as `BITBUCKET_URL` and the file as `BB_CA_FILE`, and the
links it builds are https. A browser warns about the certificate until you
trust it yourself, which vouches for `localhost` alone. The main checkout
serves https on port 7443, a worktree on a port Docker assigns. The live suite
uses http.

Bitbucket marks the cookies it sets over https Secure, and a browser keeps
http from replacing them: once a browser has signed in to a local instance over
https, an http sign-in in that browser fails until its cookies for `localhost`
are cleared.

### The SSH address

`task stack:up` also writes where this machine reaches the instance's SSH
server:

```bash
BITBUCKET_SSH_URL=ssh://localhost:7999
```

The main checkout uses port 7999, a worktree a port Docker assigns. Bitbucket's
own SSH clone links name 7999 in both cases, because that is the port inside
the container. The live suite logs in at this address to see what using a key
records.

## Version

The product version is pinned in exactly one place: the base image tag in
[`harness/Dockerfile`](harness/Dockerfile). Dependabot manages it.

`atlas-run` reads the version back out of the image at build time, so bumping
the tag moves the whole harness together and there is no second constant to keep
in sync.

### Running another release

`RELEASE` runs any release that has an `atlassian/bitbucket` image, next to this
checkout's own instance. It is how the live suite is run against the older
releases bb supports:

```bash
task test:live RELEASE=9.2.1   # starts the instance first, as without RELEASE
task stack:status RELEASE=9.2.1
task stack:down RELEASE=9.2.1
```

The image is built from the same Dockerfile with only the `FROM` tag replaced,
so the JVM and git still come from that release's own image. The instance has
its own compose project, image tag and Docker-assigned ports, and its URL goes
to `.tmp/bitbucket-<release>.env`. The `FROM` line stays a literal rather than a
build argument, because Dependabot tracks literal tags reliably.

Releases run side by side. Nothing here assumes a single instance: starting one
leaves this checkout's own instance and every other release running, and `task
stack:status RELEASE=<release>` reports on that release only. How many at
once is the `BB_STACK_MAX` limit above, and the limit is memory rather than
ports -- four Bitbucket JVMs is some 24GB. That is why a window is walked one
release after another by `task test:live:matrix`, and why running two or three
at a time is a decision about the machine rather than about the stack.

## Why the base image is the official Bitbucket image

The JVM and git must both fall inside windows the product accepts, and those
windows are narrow and version-specific. For Bitbucket 10.4.2:

- Java **21** is required (the webapp is compiled to class file version 65)
- git must be **>= 2.42** and **< 2.55**, and **2.48, 2.51, 2.52 and 2.53 are
  additionally rejected** for "critical regressions which break core
  functionality"

A rejected git is the dangerous case: the instance logs a clean
`Started BitbucketServerApplication` and only afterwards parks in `ERROR` when
the Mesh sidecar fails to wire up. Building on the official product image means
both come from Atlassian and are correct by construction for the pinned version.
`harness/Dockerfile` also rejects those git releases at build time, so that a
future base-image change fails the build rather than the suite. It prints the
JVM without asserting it, because the Java version follows the release: 9.2.1
ships Java 17.

## Database

The SDK supplies the instance's embedded database, so there is no separate
Postgres service. The live suite exercises the REST API, where behaviour is
equivalent. Anything that needs to characterise Postgres-specific behaviour
should stand up its own instance and say so explicitly rather than relying on
this stack.

## Licensing

Bitbucket Data Center is proprietary Atlassian software. This stack uses the
development licence that the Atlassian Plugin SDK issues for exactly this
purpose; use it accordingly and within Atlassian's terms.
