#!/bin/bash
# Are events raised only when the thing has happened? Runs outcome/ twice: with a plugin that handles every
# pipeline point (rows go one by one), and with one that only listens (rows go in batches).
# PGBIN=<PostgreSQL 18 bin> ./outcome.sh OUTDIR
set -euo pipefail; : "${PGBIN:?}"; mkdir -p "${1:?OUTDIR}"; O=$(realpath "$1"); cd "$(dirname "$0")"
X=$("$PGBIN/pg_config" --pgxs); L=$("$PGBIN/pg_config" --pkglibdir)
late() { make -s -C latefail -f "$X" PGXS="$X" MODULES=latefail PG_CONFIG="$PGBIN/pg_config" "$1" >/dev/null; }
late install; late clean; chmod a+r "$L"/latefail.*
one() {
  export WORK=${WORK:-/tmp/outcome}.$1 PRELOAD=latefail PROBE_TRANSFORMS=app.t.v; export PROBE_LOG=$WORK.probe
  [ "$1" = handles ] || export PROBE_EVENTS_ONLY=1
  rm -rf "$PROBE_LOG" "$WORK.dir"; mkdir -p "$WORK.dir/probe"
  go build -o "$WORK.dir/probe/probe" ./probe; go build -o "$WORK.dir/outcome" ./outcome
  echo '{"name": "probe", "version": "1", "command": ["./probe"]}' >"$WORK.dir/probe/manifest.json"
  trap '../cluster.sh stop' EXIT
  TMPDIR=$WORK.dir VDB_PLUGIN_DIR=$WORK.dir ../cluster.sh start >/dev/null
  S="$PGBIN/psql -X -q -v ON_ERROR_STOP=1 -h $WORK -U postgres"
  $S -p 5701 -d app -f tables.sql -f rows.sql -f outcome/tables.sql; $S -h "$WORK/own" -p 5702 -d app -f tables.sql -f outcome/tables.sql -f ../../internal/schema/mirror.sql 2>/dev/null
  "$WORK.dir/outcome" "host=$WORK port=5702 user=postgres dbname=app sslmode=disable" "$PROBE_LOG"
}
(one handles) >"$O/handles.txt" 2>&1 & a=$!; (one listens) >"$O/listens.txt" 2>&1 & b=$!
bad=0; wait $a || bad=1; wait $b || bad=1; tail -qn 1 "$O/handles.txt" "$O/listens.txt"; exit $bad
