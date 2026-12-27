#!/bin/bash
# what the messages between Go and PostgreSQL cost. PostgreSQL must be a normal build, without assertions.
# PGBIN=<PostgreSQL 18 bin> ./speed.sh [OUTDIR] [flags of ../speed, such as -rows 100000]     Build first: make build plugin
cd "$(dirname "$0")"; : "${PGBIN:?}"; O=${1:-results/speed}; shift; mkdir -p "$O"; O=$(cd "$O"; pwd); export WORK=${WORK:-/tmp/s2run}
B=${VDB_BIN:-../bin/harness}
{ "$PGBIN/postgres" --version; echo "configure: $("$PGBIN/pg_config" --configure)"; echo "flags: $("$PGBIN/pg_config" --cflags)"
  go version; uname -srm; grep -m1 "model name" /proc/cpuinfo; echo "$(nproc) CPUs, $(awk '/MemTotal/{print int($2/1048576)}' /proc/meminfo) GB"; go version -m "$B" | grep vdb-core; } >"$O/environment.txt"
# The statement log is what the correctness tests read. It would slow the Source down, so it is off here.
SOURCE_LOG=none ./cluster.sh start
date; "$(dirname "$B")/speed" -source "host=$WORK port=5701 user=postgres" -vdb "host=$WORK port=5702 user=postgres" -mirror ../internal/schema/mirror.sql -out "$O" "$@" 2>&1 | tee "$O/log.txt"; date
./cluster.sh stop
