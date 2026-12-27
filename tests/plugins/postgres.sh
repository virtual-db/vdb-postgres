#!/bin/bash
# The cases of steps/ on VDB for Postgres with the probe plugin. PGBIN=<PostgreSQL 18 bin> ./postgres.sh OUTFILE
set -euo pipefail; : "${PGBIN:?}"; mkdir -p "$(dirname "$1")"; O=$(realpath "$1"); cd "$(dirname "$0")"
[ -z "${LIMITS:-}" ] || export VDB_DELTA_MAX_BYTES=200000 VDB_SOURCE_SNAPSHOT_IDLE_TIMEOUT=300ms VDB_SOURCE_SNAPSHOT_MAX_AGE=1s # see steps/main.go
export WORK=${WORK:-/tmp/plugrun} PROBE_LOG=${WORK:-/tmp/plugrun}.probe PROBE_TRANSFORMS=app.t.v
rm -rf "$PROBE_LOG" "$WORK.dir"; mkdir -p "$WORK.dir/probe"
go build -o "$WORK.dir/probe/probe" ./probe; go build -o "$WORK.dir/steps" ./steps
echo '{"name": "probe", "version": "1", "command": ["./probe"]}' >"$WORK.dir/probe/manifest.json"
trap '../cluster.sh stop' EXIT
VDB_PLUGIN_DIR=$WORK.dir ../cluster.sh start >/dev/null
S="$PGBIN/psql -X -q -v ON_ERROR_STOP=1 -h $WORK -U postgres"
$S -p 5701 -d app -f tables.sql -f rows.sql
$S -h "$WORK/own" -p 5702 -d app -f tables.sql -f ../../internal/schema/mirror.sql -c "CREATE ROLE test_admin LOGIN SUPERUSER" -c "CREATE ROLE refused LOGIN" 2>/dev/null
sleep 0.5; : >"$PROBE_LOG.setup"; grep server.start "$PROBE_LOG" >"$PROBE_LOG.start" || true; cp "$PROBE_LOG" "$PROBE_LOG.setup"
"$WORK.dir/steps" postgres "host=$WORK port=5702 user=USER dbname=app sslmode=disable" "$PROBE_LOG" \
  "host=$WORK port=5701 user=postgres dbname=app sslmode=disable" >"$O"
[ -z "${LIMITS:-}" ] || exit 0
# A client that leaves at once: what it did must still reach the plugin.
go build -o "$WORK.dir/leave" ./leave
"$WORK.dir/leave" "host=$WORK port=5702 user=postgres dbname=app sslmode=disable" "$PROBE_LOG" 500 >&2
