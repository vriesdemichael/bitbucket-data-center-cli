#!/usr/bin/env bash
# bb's side of the client tests in tests/clients: what the harness,
# vriesdemichael/mcp-client-tests, needs from bb before it runs bb's MCP views in
# real clients.
#
#   seed      makes the pull request the scenarios open, VIEW/ledger#1, on the
#             checkout's Bitbucket. It is left in place for the next run, and the
#             live suite's purge does not touch VIEW.
#   prepare   builds bb for linux/amd64 into tests/clients/bin, and writes
#             tests/clients/server.env, the address and credential bb gets in the
#             server's container.
#   image     prints the harness image of the release that
#             .github/workflows/client-tests.yml uses, as that release's
#             compose.yaml names it, by its digest.
#   run       seeds, prepares and runs the clients named after it, or every
#             client, one after another, each in a Compose project of its own,
#             with the release the workflow uses. Each client's run is left in
#             tests/clients/out/<client>.
#
# The checkout's Bitbucket comes from `task stack:up`. Its address is
# BITBUCKET_URL, or else the one in .tmp/bitbucket.env. Its admin credential is
# ADMIN_USER and ADMIN_PASSWORD, from the environment or a .env file, as the
# stack's own scripts take them.
#
# Usage: scripts/client-tests.sh seed | prepare | image | run [client...]
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

folder=tests/clients
work=.tmp/client-tests
workflow=.github/workflows/client-tests.yml
all_clients="vscode codex claude-desktop claude-code goose"
mkdir -p "$work"
host_bb="$work/bb-host$(go env GOEXE)"

# instance finds the checkout's Bitbucket and its admin credential.
instance() {
  # The address as the caller gives it, read before any .env, which names an
  # address of its own: the main checkout's instance.
  local caller_url=${BITBUCKET_URL:-} main_checkout env_file
  # The credential, from the environment, this checkout's .env, or, in a linked
  # worktree, which has none, the main checkout's.
  main_checkout=$(dirname "$(git rev-parse --path-format=absolute --git-common-dir)")
  for env_file in .env "$main_checkout/.env"; do
    if [ -z "${ADMIN_USER:-}" ] && [ -f "$env_file" ]; then
      set -a
      # shellcheck disable=SC1090
      . "$env_file"
      set +a
    fi
  done
  : "${ADMIN_USER:?ADMIN_USER is needed, as in .env}" "${ADMIN_PASSWORD:?ADMIN_PASSWORD is needed, as in .env}"
  if [ -n "$caller_url" ]; then
    BITBUCKET_URL=$caller_url
  else
    [ -f .tmp/bitbucket.env ] || { echo "no BITBUCKET_URL and no .tmp/bitbucket.env: run task stack:up first" >&2; exit 1; }
    # shellcheck disable=SC1091
    . .tmp/bitbucket.env
  fi
  : "${BITBUCKET_URL:?names no Bitbucket}"
}

# bb_host runs bb on this machine against the checkout's Bitbucket, as admin,
# with nothing stored or asked.
bb_host() {
  BITBUCKET_URL=$BITBUCKET_URL BITBUCKET_USERNAME=$ADMIN_USER BITBUCKET_PASSWORD=$ADMIN_PASSWORD \
    BB_DISABLE_STORED_CONFIG=1 BB_NO_PROMPT=1 "$host_bb" "$@"
}

seed() {
  instance
  go build -o "$host_bb" ./cmd/bb
  if bb_host pr view 1 --repo VIEW/ledger >/dev/null 2>&1; then
    echo "VIEW/ledger#1 is there"
    return
  fi
  bb_host project create VIEW --name "Views" >/dev/null 2>&1 || true
  bb_host repo create --project VIEW --name ledger --default-branch main >/dev/null 2>&1 || true

  local repo auth
  repo=$(mktemp -d)
  git -C "$repo" init -q -b main
  git -C "$repo" -c user.email=clienttests@example.invalid -c user.name="Client tests" commit -q --allow-empty -m "Initial commit"
  printf '# Ledger\n' >"$repo/README.md"
  git -C "$repo" add README.md
  git -C "$repo" -c user.email=clienttests@example.invalid -c user.name="Client tests" commit -q -m "Add a readme"
  git -C "$repo" checkout -q -b feature/rounding
  printf 'def round_cents(x):\n    return round(x, 2)\n' >"$repo/money.py"
  git -C "$repo" add money.py
  git -C "$repo" -c user.email=clienttests@example.invalid -c user.name="Client tests" commit -q -m "Round to cents"
  auth=$(printf '%s:%s' "$ADMIN_USER" "$ADMIN_PASSWORD" | base64 | tr -d '\n')
  git -C "$repo" -c credential.helper= -c "http.extraHeader=Authorization: Basic $auth" \
    push -q "$BITBUCKET_URL/scm/view/ledger.git" main feature/rounding
  rm -rf "$repo"
  bb_host pr create --repo VIEW/ledger --from-ref feature/rounding --to-ref main \
    --title "Round amounts to cents" --description "Rounds every amount to two decimals." \
    --no-default-reviewers --no-codeowners
  bb_host pr view 1 --repo VIEW/ledger >/dev/null
  echo "VIEW/ledger#1 is seeded"
}

# prepare gives the server's container bb and the way to the checkout's
# Bitbucket, which it reaches through Docker's host gateway on the same port.
prepare() {
  instance
  mkdir -p "$folder/bin" "$folder/out"
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o "$folder/bin/bb" ./cmd/bb
  local rest port
  rest=${BITBUCKET_URL#*://}
  rest=${rest%%/*}
  port=${rest##*:}
  [ "$port" != "$rest" ] || port=80
  (
    umask 077
    printf 'BITBUCKET_URL=http://host.docker.internal:%s\nBITBUCKET_USERNAME=%s\nBITBUCKET_PASSWORD=%s\n' \
      "$port" "$ADMIN_USER" "$ADMIN_PASSWORD" >"$folder/server.env"
  )
  echo "bb and server.env are in $folder"
}

# release is the harness release the workflow uses, from the comment beside its
# pinned commit, which Dependabot moves with the commit.
release() {
  local tag
  tag=$(sed -n 's/.*uses: vriesdemichael\/mcp-client-tests@[0-9a-f]\{40\} # \(v[0-9][0-9.]*\).*/\1/p' "$workflow" | head -n 1)
  [ -n "$tag" ] || { echo "$workflow names no release of vriesdemichael/mcp-client-tests" >&2; exit 1; }
  echo "$tag"
}

# compose_file is the release's compose.yaml, downloaded once.
compose_file() {
  local tag file
  tag=$(release)
  file="$work/compose-$tag.yaml"
  if [ ! -s "$file" ]; then
    curl -fsSL --retry 3 -o "$file.part" "https://github.com/vriesdemichael/mcp-client-tests/releases/download/$tag/compose.yaml"
    mv "$file.part" "$file"
  fi
  echo "$file"
}

image() {
  local file found
  file=$(compose_file)
  found=$(sed -n 's/.*\${CLIENTTESTS_IMAGE:-\([^}]*\)}.*/\1/p' "$file" | head -n 1)
  [ -n "$found" ] || { echo "$file names no image" >&2; exit 1; }
  echo "$found"
}

run() {
  local compose clients client status=0
  compose=$(compose_file)
  seed
  prepare
  clients=${*:-$all_clients}
  for client in $clients; do
    echo "== $client, with mcp-client-tests $(release)"
    docker compose --project-directory "$folder" -p "bb-clienttests-$client" -f "$compose" -f "$folder/compose.yaml" \
      up --force-recreate --exit-code-from "$client" "$client" || status=1
    docker compose --project-directory "$folder" -p "bb-clienttests-$client" -f "$compose" -f "$folder/compose.yaml" down
  done
  exit "$status"
}

case "${1:-}" in
  seed) seed ;;
  prepare) prepare ;;
  image) image ;;
  run)
    shift
    run "$@"
    ;;
  *)
    echo "usage: $0 seed | prepare | image | run [client...]" >&2
    exit 2
    ;;
esac
