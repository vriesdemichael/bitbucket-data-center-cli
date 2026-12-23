# Bitbucket Data Center test instance, licensed by the Atlassian Plugin SDK.
#
# The SDK provisions the product from Atlassian's public Maven repository and
# installs a short-lived development licence automatically (3 hours, 12 users,
# reissued on every start). No licence key and no Atlassian account are
# required, so this stack runs unchanged on forks and on any contributor's
# machine.
#
# Why the base image is the official Bitbucket image rather than a plain JDK:
# the JVM and git must both fall inside the window the product accepts, and
# those windows are narrow and change between releases: one release can require
# Java 21 and git >= 2.42, reject git >= 2.55, and additionally reject 2.48,
# 2.51, 2.52 and 2.53 for "critical regressions". A rejected git is
# especially nasty: the instance logs a clean "Started BitbucketServerApplication"
# and only then parks in ERROR when the Mesh sidecar fails. Inheriting both from
# the product image means they are correct by construction for whichever version
# is pinned below.
#
# The image tag is therefore the single pin of the product under test.
# Dependabot manages it, and the product version is read back out of the image
# at build time so nothing has to be kept in sync by hand. scripts/stack.sh
# builds this same file on another release's image for a run against an older
# release, replacing only this line.
FROM atlassian/bitbucket:11.0.0

ENV DEBIAN_FRONTEND=noninteractive
ENV JAVA_HOME=/opt/java/openjdk

RUN apt-get update \
    && apt-get install -y --no-install-recommends unzip \
    && rm -rf /var/lib/apt/lists/*

# Single source of truth for the product version: the image itself.
RUN sed -n 's/^build\.version[[:space:]]*=[[:space:]]*//p' \
        /opt/atlassian/bitbucket/app/WEB-INF/classes/build.properties \
        | tr -d '[:space:]' > /bitbucket-version \
    && test -s /bitbucket-version \
    && echo "Bitbucket version: $(cat /bitbucket-version)"

# Fail the build, not the test suite, if the toolchain ever drifts outside the
# product's supported window. This should never fire while the base image is the
# official one — it exists so that a future base change surfaces here instead of
# as an unexplained ERROR state mid-run.
#
# The JVM's major version is printed, not asserted: it follows the release, and
# this file also builds older ones, which run on an older Java. A base
# that is not a Bitbucket product image already fails at the version read above.
RUN java -version 2>&1 | head -1 \
    && git --version \
    && git --version | grep -qvE ' 2\.(48|51|52|53)\.'

RUN mkdir -p /opt/atlassian-sdk \
    && curl -fsSL -o /tmp/sdk.tgz \
        "https://marketplace.atlassian.com/download/plugins/atlassian-plugin-sdk-tgz" \
    && tar -xzf /tmp/sdk.tgz -C /opt/atlassian-sdk --strip-components=1 \
    && rm /tmp/sdk.tgz

ENV ATLAS_HOME=/opt/atlassian-sdk
ENV PATH="/opt/atlassian-sdk/bin:${PATH}"

# Maven writes download progress as carriage-return redraws meant for a
# terminal. A CI log has no terminal to redraw, so every update becomes its own
# line: the stack step emitted about 8,000 of them -- "Progress (1): 12/14 MB"
# over and over -- out of roughly 9,900 lines total, burying the two or three
# lines anybody reads.
#
# Set on the image rather than per command so it covers the builds below and
# atlas-run at container start. MAVEN_ARGS is read by Maven 3.9+, which the SDK
# bundles.
#
# MAVEN_OPTS would silence the same output through an slf4j property and would
# reach wrappers that do not forward MAVEN_ARGS, but setting it here replaces
# whatever heap flags atlas-run relies on for the product JVM. That trade --
# risking an out-of-memory four minutes into a CI run to tidy a log -- is not
# worth taking.
ENV MAVEN_ARGS="--batch-mode --no-transfer-progress"

WORKDIR /work

# A Maven repository to start from. In a checkout maven-seed holds only its
# .gitignore, and every artifact below and at the instance's first start comes
# from the network. CI fills it from the Actions cache, so a job downloads
# nothing it downloaded before.
#
# Without it, each CI job asks Maven Central for about 1,300 files: 528 to
# scaffold below and 738 more when atlas-run first starts the product. Maven
# Central limits how many requests one address may make, and GitHub's runners
# share their addresses with other jobs. A runner it refuses answers each
# request 429, Maven waits 5, 10 and 15 seconds before giving up on it, and
# the build stops making progress.
#
# The cache may hold the repository of an earlier release, so it can still
# hold that release's product war. At 369MB for 11.0.0, the war is more than
# a third of the repository, and only this release's war is ever read. The
# others are removed so the repository, and the cache it is saved back to,
# stays close to the size of one release.
COPY maven-seed/ /root/.m2/repository/
RUN wars=/root/.m2/repository/com/atlassian/bitbucket/server/bitbucket-webapp \
    && if [ -d "${wars}" ]; then \
        find "${wars}" -mindepth 1 -maxdepth 1 -type d ! -name "$(cat /bitbucket-version)" \
            -exec rm -rf {} +; \
    fi

# AMPS drives everything from a plugin project. We never build or install a
# plugin — the project exists only to give atlas-run a pom to read. Scaffolding
# it at build time keeps startup deterministic and offline-ish.
#
# The project is scaffolded with the AMPS version below, and atlas-run reads
# the version from the project, so this is the AMPS that starts the product.
# The SDK download bundles an older one, 9.1.1, which launches the product
# through Spring Boot's org.springframework.boot.loader.WarLauncher. Bitbucket
# 11 is built on Spring Boot 4, which moved that class, and the bundled AMPS
# fails to start it: "Could not find or load main class". A newer AMPS chooses
# the launcher by the product's version, so it starts every release in the
# window.
#
# Nothing proposes a newer AMPS the way Dependabot proposes the base image.
# Raise it when a release the stack cannot start needs one.
#
# archetypeCatalog=internal keeps the archetype plugin from fetching Maven
# Central's catalog, which does not list Atlassian's archetype: it finds the
# archetype in the repositories either way. That fetch is the only request
# this step makes when the Maven repository above already holds everything.
ARG AMPS_VERSION=9.14.0
RUN atlas-create-bitbucket-plugin \
        --maven-plugin-version "${AMPS_VERSION}" \
        --artifact-id harness \
        --group-id com.atlassian.bitbucket.harness \
        --version 1.0 \
        --package com.atlassian.bitbucket.harness \
        --non-interactive \
        -DarchetypeCatalog=internal

# Warm the largest artifact so a cold start is not dominated by one download.
RUN /opt/atlassian-sdk/apache-maven-3.9.8/bin/mvn -q --batch-mode --no-transfer-progress \
        -gs /opt/atlassian-sdk/apache-maven-3.9.8/conf/settings.xml \
        dependency:get \
        -Dartifact="com.atlassian.bitbucket.server:bitbucket-webapp:$(cat /bitbucket-version):war" \
    || echo "WARN: could not pre-fetch bitbucket-webapp; it will download on first start"

# A certificate for localhost, which the https connector docker/compose.yml
# configures serves. Self-signed and no CA, so trusting it vouches for
# localhost alone; scripts/stack.sh copies it out for bb's --ca-file. After the
# large layers, so it changes only when they do.
RUN keytool -genkeypair -alias tomcat -keyalg RSA -keysize 2048 -validity 3650 \
        -dname "CN=localhost" -ext "SAN=dns:localhost,ip:127.0.0.1" -ext "BC=ca:false" \
        -keystore /bitbucket-tls.p12 -storetype PKCS12 -storepass changeit \
    && keytool -exportcert -rfc -alias tomcat -keystore /bitbucket-tls.p12 -storepass changeit \
        -file /bitbucket-tls.crt

# How old the SDK licence may get before the instance stops itself: 2h58m, two
# minutes before the three hours it is issued for run out. start-bitbucket.sh
# stops the container at this age, and the compose healthcheck and the live
# suite read the same number, so they cannot disagree about when that is.
ENV BB_LICENCE_RETIRE_SECONDS=10680

COPY start-bitbucket.sh /usr/local/bin/start-bitbucket.sh
RUN chmod +x /usr/local/bin/start-bitbucket.sh

EXPOSE 7990 7999 8443

# The base image ships an entrypoint that starts the bundled Bitbucket. We run
# the SDK-provisioned instance instead, so clear it.
ENTRYPOINT []
CMD ["/usr/local/bin/start-bitbucket.sh"]
