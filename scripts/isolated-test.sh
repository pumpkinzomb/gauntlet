#!/usr/bin/env bash
# Run ARTEX Go tests inside disposable Docker containers, for a machine whose
# local Go toolchain is older than go.mod's floor (this repo needs Go 1.26+).
#
# Replaces the ad-hoc, hand-rolled pattern used during development: a cold
# golang+postgres container pair started from scratch every time, with
# otherwise-independent checks (the committed tree, a single commit tested
# alone, the CI root-permission suite) run one at a time with sleep/poll.
#
# This script instead:
#   - reuses Go module/build caches across invocations via named Docker
#     volumes (gauntlet-test-gomodcache / gauntlet-test-gocache), so repeat
#     runs don't redownload or rebuild from scratch
#   - runs every requested part CONCURRENTLY, each against its own isolated
#     Postgres database inside one shared postgres container
#   - cleans up its own containers/network on exit (success or failure),
#     leaving the cache volumes in place for next time
#
# Usage:
#   scripts/isolated-test.sh [options]
#
# Must be run with the current directory inside the repo (or a worktree of
# it) you want to test.
#
# Options:
#   --commit-only <ref>   test <ref> alone (via `git archive`) instead of the
#                          working tree's HEAD
#   --also <ref>          ALSO test <ref>, concurrently with the main part
#                          (repeatable)
#   --as-root              also run the CI root-permission test suite against
#                          the main part's ref, matching the exact invocation
#                          in .github/workflows/ci.yml lines 173-181:
#                            go test -race -c -o server.test ./server
#                            ./server.test -test.v -test.run 'Test(PermissionMigration|RunDir|ShareTask|ShareRun|ShareWith|TaskArchiveRestoreRunDirOwnership|PrepareExecPrivilege|IsolationSelf|LockDown|OpenJepaDir)'
#                          (no sudo needed: the test container's default user
#                          is already root)
#   --skip-main            don't test the main ref itself (useful to run only
#                          --also refs and/or --as-root)
#   -h, --help             show this help
#
# Every requested part is reported PASS/FAIL with its full test output at the
# end. Exit code is non-zero if any part failed.
#
# Env overrides: GAUNTLET_TEST_GO_IMAGE (default golang:1.26-alpine),
# GAUNTLET_TEST_PG_IMAGE (default pgvector/pgvector:0.8.1-pg17).
set -euo pipefail
cd "$(dirname "$0")/.."

GO_IMAGE="${GAUNTLET_TEST_GO_IMAGE:-golang:1.26-alpine}"
PG_IMAGE="${GAUNTLET_TEST_PG_IMAGE:-pgvector/pgvector:0.8.1-pg17}"
GOMODCACHE_VOLUME=gauntlet-test-gomodcache
GOCACHE_VOLUME=gauntlet-test-gocache

MAIN_REF=HEAD
SKIP_MAIN=0
AS_ROOT=0
ALSO_REFS=()

usage() { sed -n '2,42p' "$0" | sed 's/^# \?//'; }

while [ $# -gt 0 ]; do
  case "$1" in
    --commit-only) MAIN_REF=$2; shift 2 ;;
    --also) ALSO_REFS+=("$2"); shift 2 ;;
    --as-root) AS_ROOT=1; shift ;;
    --skip-main) SKIP_MAIN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ "$SKIP_MAIN" -eq 1 ] && [ "$AS_ROOT" -eq 1 ] && [ ${#ALSO_REFS[@]} -eq 0 ]; then
  echo "note: --skip-main with --as-root and no --also tests the root suite against $MAIN_REF anyway" >&2
fi

RUN_ID="r$$$(date +%s 2>/dev/null || echo 0)"
NET="gntl-test-net-$RUN_ID"
PG="gntl-test-pg-$RUN_ID"
GO="gntl-test-go-$RUN_ID"
WORKDIR=$(mktemp -d)

cleanup() {
  docker rm -f "$GO" "$PG" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
  rm -rf "$WORKDIR"
}
trap cleanup EXIT

echo "==> setting up isolated test environment ($RUN_ID)"
docker network create "$NET" >/dev/null
docker volume create "$GOMODCACHE_VOLUME" >/dev/null
docker volume create "$GOCACHE_VOLUME" >/dev/null

docker run -d --name "$PG" --network "$NET" \
  -e POSTGRES_USER=artex -e POSTGRES_PASSWORD=testpass -e POSTGRES_DB=artex \
  "$PG_IMAGE" >/dev/null

# Mount caches outside /root: /root itself is 0700 on this image, which
# blocks a non-root user from even traversing into it, no matter how open
# the mounted subdirectory's own permissions are.
docker run -d --name "$GO" --network "$NET" \
  -v "$GOMODCACHE_VOLUME":/gocache/mod \
  -v "$GOCACHE_VOLUME":/gocache/build \
  -w /work "$GO_IMAGE" sleep infinity >/dev/null

echo "==> installing container prerequisites (gcc for -race, bash, curl, python3, postgres client)"
docker exec "$GO" sh -c 'apk add --no-cache git gcc musl-dev bash curl postgresql-client python3 >/dev/null'

# CI's ordinary `go test ./...` job runs as a non-root user, so the
# AsRoot-tagged tests self-skip there; only the dedicated root-permission job
# runs them, as a standalone binary, run alone (see .github/workflows/ci.yml
# "root permission migration regressions"). This container's default user is
# root, so without a non-root user, every "normal" part would also try to run
# those AsRoot tests, and — unlike CI's single serialized job — multiple
# concurrent "normal" parts sharing this one container's root session collide
# on the same exec-wrap/isolation state and fail for reasons that have
# nothing to do with the code under test. Create a non-root user for "normal"
# parts and keep "root" mode (the explicit --as-root ask) running as the
# container's real root, matching CI's split.
# Not uid 10001: that is the executor's (server.DefaultExecUID), and tests that
# tell the server from the executor by uid fail when the two are the same.
docker exec "$GO" sh -c 'adduser -D -u 1001 artextest >/dev/null 2>&1 || true'
# Module/build caches are volumes owned by root; open them up so the
# non-root test user can read (and populate) them too.
docker exec "$GO" sh -c 'mkdir -p /gocache/mod /gocache/build && chmod -R a+rwX /gocache'
GO_CACHE_ENV="-e GOMODCACHE=/gocache/mod -e GOCACHE=/gocache/build -e HOME=/root"

echo "==> waiting for postgres"
for _ in $(seq 1 30); do
  if docker exec "$PG" pg_isready -U artex >/dev/null 2>&1; then
    break
  fi
  sleep 1
done
docker exec "$PG" pg_isready -U artex

# Parts to run: name, ref, extra go-test args ("" for none, "ROOT" sentinel
# for the root-permission suite).
PART_NAMES=()
PART_REFS=()
PART_MODES=()  # "normal" or "root"

if [ "$SKIP_MAIN" -eq 0 ]; then
  PART_NAMES+=("main-$MAIN_REF")
  PART_REFS+=("$MAIN_REF")
  PART_MODES+=("normal")
fi
for ref in "${ALSO_REFS[@]:-}"; do
  [ -n "$ref" ] || continue
  PART_NAMES+=("also-$ref")
  PART_REFS+=("$ref")
  PART_MODES+=("normal")
done
if [ "$AS_ROOT" -eq 1 ]; then
  PART_NAMES+=("as-root-$MAIN_REF")
  PART_REFS+=("$MAIN_REF")
  PART_MODES+=("root")
fi

if [ ${#PART_NAMES[@]} -eq 0 ]; then
  echo "nothing to do: --skip-main with no --also and no --as-root" >&2
  exit 2
fi

# Extract each distinct ref exactly once into its own directory in the
# container, then create one isolated Postgres DB per part (DBs are
# per-part, not per-ref, so the root-suite run against the same ref as the
# main run still gets its own database).
#
# macOS ships bash 3.2 (no associative arrays), so track "already extracted"
# refs with a plain list instead of `declare -A`. The target directory name
# is a pure function of the ref, computed by ref_dir().
ref_dir() { echo "src-$(echo "$1" | tr -c 'a-zA-Z0-9' '-')"; }

EXTRACTED_REFS=" "
for ref in "${PART_REFS[@]}"; do
  case "$EXTRACTED_REFS" in
    *" $ref "*) continue ;;
  esac
  EXTRACTED_REFS="$EXTRACTED_REFS$ref "
  dir=$(ref_dir "$ref")
  echo "==> exporting $ref into $dir"
  docker exec "$GO" mkdir -p "/work/$dir"
  git archive "$ref" | docker exec -i "$GO" tar -x -C "/work/$dir"

  # Download modules for this ref SERIALLY, with retries, before any
  # concurrent `go test` runs start. Several `go test`/`go build` processes
  # all cold-fetching the same modules from proxy.golang.org at once (one per
  # part, sharing this container's one network stack) reliably produced TLS
  # handshake timeouts here. Once modules are in the shared GOMODCACHE
  # volume, the later parallel part runs just reuse them.
  echo "==> pre-fetching Go modules for $dir (serial, with retries)"
  ok=0
  for attempt in 1 2 3; do
    if docker exec $GO_CACHE_ENV "$GO" sh -c "cd /work/$dir && go mod download"; then
      ok=1
      break
    fi
    echo "   module download attempt $attempt failed, retrying..."
    sleep 5
  done
  if [ "$ok" -ne 1 ]; then
    echo "module download failed after 3 attempts for $dir" >&2
    exit 1
  fi
done

LOG_DIR="$WORKDIR/logs"
mkdir -p "$LOG_DIR"
PIDS=()
for i in "${!PART_NAMES[@]}"; do
  name=${PART_NAMES[$i]}
  ref=${PART_REFS[$i]}
  mode=${PART_MODES[$i]}
  dir=$(ref_dir "$ref")
  dbname="artextest_$(echo "$name" | tr -c 'a-zA-Z0-9' '_')"
  docker exec "$PG" sh -c "dropdb -U artex --if-exists '$dbname'; createdb -U artex '$dbname'" >/dev/null
  dsn="postgres://artex:testpass@$PG:5432/$dbname?sslmode=disable"
  log="$LOG_DIR/$name.log"
  if [ "$mode" = "root" ]; then
    cmd="cd /work/$dir && go test -race -c -o /tmp/server-$name.test ./server && /tmp/server-$name.test -test.v -test.run 'Test(PermissionMigration|RunDir|ShareTask|ShareRun|ShareWith|TaskArchiveRestoreRunDirOwnership|PrepareExecPrivilege|IsolationSelf|LockDown|OpenJepaDir)'"
  else
    cmd="cd /work/$dir && ARTEX_PG_DSN='$dsn' go test -p 1 ./..."
  fi
  # docker exec can return 0 when the daemon drops its stream halfway, so a
  # part passes only when its own exit status reached the log.
  mark='rc=$?; echo "part exit: $rc"; exit $rc'
  echo "==> starting part: $name ($mode, ref=$ref)"
  # GOMODCACHE (read-only once downloaded) is shared across parts, but each
  # part gets its OWN GOCACHE subdirectory. Go's build cache uses lock files
  # to stay safe under concurrent use, but that didn't hold up cleanly here
  # under concurrent writers from separate docker-exec'd processes sharing
  # one mounted volume (observed: "permission denied" opening another
  # part's in-progress cache entry) — giving each part its own build cache
  # avoids the cross-part race entirely, at the cost of not sharing build
  # cache *between* parts (each part still benefits from caching across
  # repeated runs of itself).
  part_gocache_dir="/gocache/build-$(echo "$name" | tr -c 'a-zA-Z0-9' '-')"
  docker exec "$GO" sh -c "mkdir -p '$part_gocache_dir' && chmod a+rwX '$part_gocache_dir'"
  if [ "$mode" = "root" ]; then
    # Deliberately root: this is the one part that's supposed to exercise
    # the privileged path, matching CI's own root-permission job.
    docker exec -e ARTEX_PG_DSN="$dsn" $GO_CACHE_ENV -e GOCACHE="$part_gocache_dir" "$GO" sh -c "$cmd; $mark" >"$log" 2>&1 &
  else
    # Non-root, like CI's ordinary go-test job: the AsRoot-tagged tests
    # self-skip here instead of colliding with the dedicated root part.
    docker exec -u artextest -e ARTEX_PG_DSN="$dsn" $GO_CACHE_ENV -e GOCACHE="$part_gocache_dir" -e HOME=/home/artextest "$GO" sh -c "$cmd; $mark" >"$log" 2>&1 &
  fi
  PIDS+=($!)
done

echo "==> waiting for ${#PIDS[@]} part(s) to finish"
OVERALL=0
for i in "${!PIDS[@]}"; do
  name=${PART_NAMES[$i]}
  if wait "${PIDS[$i]}" && [ "$(tail -n 1 "$LOG_DIR/$name.log")" = "part exit: 0" ]; then
    status="PASS"
  else
    status="FAIL"
    OVERALL=1
  fi
  echo
  echo "=== $name: $status ==="
  cat "$LOG_DIR/$name.log"
done

echo
if [ "$OVERALL" -ne 0 ]; then
  echo "isolated-test FAILED" >&2
else
  echo "isolated-test passed"
fi
exit "$OVERALL"
