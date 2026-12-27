#!/bin/bash
# Every comparison test except the one on VDB for MySQL (plugins/mysql.sh). About an hour on 4 cores.
# PGBIN=<PostgreSQL 18 bin> PGSRC=<its built source tree> ./run.sh [OUTDIR]     Build first: make build plugin
# Runs as root on Linux (the servers run as user postgres) or as an ordinary user.
# A short run: RUNS=1 LONG=3 SHORT=105 WHOLE=202 ./run.sh
cd "$(dirname "$0")"; : "${PGBIN:?}" "${PGSRC:?}"; mkdir -p "${1:-results}"; O=$(cd "${1:-results}"; pwd); export WORK=${WORK:-/tmp/s1run}
[ -x ../bin/harness ] && [ -x ../bin/stress ] || { echo "run 'make build' first"; exit 1; }
[ -f "$("$PGBIN/pg_config" --pkglibdir)/vdb.so" ] || { echo "vdb.so is not in this PostgreSQL: run 'make plugin' first"; exit 1; }
{ "$PGBIN/postgres" --version; "$PGBIN/pg_config" --configure; go version; uname -srm; } >"$O/environment.txt"
{ date; ./cluster.sh start; ./compare.sh "$O"; ./keys.sh "$O"; ./causes.sh "$O"; ./special.sh "$O"
  ./cluster.sh start; SPECS=$PWD/specs KILL=150 ./isosource.py "$O/specs" delete-every large-update; ./repeat.sh "$O/isolation" "${RUNS:-20}"; ./stress-all.sh "$O/stress"; date; } 2>&1 | tee "$O/summary.txt"
./cluster.sh stop
