#!/bin/bash
# Starts the three processes of a test: the Source (:5701), VDB's stock
# PostgreSQL with vdb.so (:5702) and the Go program. Usage: cluster.sh start|stop
set -euo pipefail
ulimit -c unlimited
: "${PGBIN:?set PGBIN to a PostgreSQL 18 bin directory}" "${WORK:=/tmp/s1run}"
KIT=$(cd "$(dirname "$0")" && pwd)
as() { if [ "$(id -u)" = 0 ]; then runuser -u postgres -- "$@"; else "$@"; fi; }
stop() {
  for d in vdb source; do [ -d "$WORK/$d" ] && as "$PGBIN/pg_ctl" -D "$WORK/$d" -m immediate stop >/dev/null 2>&1 || true; done
  [ -f "$WORK/engine.pid" ] && kill "$(cat "$WORK/engine.pid")" 2>/dev/null || true
}
stop
[ "${1:-start}" = stop ] && exit 0
rm -rf "$WORK"; mkdir -p "$WORK"; [ "$(id -u)" = 0 ] && chown postgres "$WORK"
for d in source vdb; do as "$PGBIN/initdb" -D "$WORK/$d" -U postgres --locale=C --encoding=UTF8 -A trust >/dev/null; done
as tee -a "$WORK/source/postgresql.conf" "$WORK/vdb/postgresql.conf" >/dev/null <<C
fsync=off
autovacuum=off
max_connections=200
listen_addresses=''
unix_socket_directories='$WORK'
C
echo "log_statement=${SOURCE_LOG:-all}
log_line_prefix='%m [%p] %u@%d '" | as tee -a "$WORK/source/postgresql.conf" >/dev/null
as "$PGBIN/pg_ctl" -w -D "$WORK/source" -o "-p 5701" -l "$WORK/source.log" start >/dev/null
P() { as "$PGBIN/psql" -X -q -v ON_ERROR_STOP=1 -h "$WORK" -U postgres "$@"; }
own() { P -h "$WORK/own" -p 5702 "$@"; } # a session of VDB's own: no plugin hears of it
P -p 5701 -c "CREATE DATABASE app" -c "CREATE DATABASE oracle" -c "CREATE ROLE vdb_service LOGIN" -c "GRANT pg_read_all_data TO vdb_service"
for db in app oracle; do P -p 5701 -d $db -f "$KIT/schema.sql" -f "$KIT/data.sql"; done
# Clients connect to the Go program, at port 5702 of $WORK. VDB's PostgreSQL has a folder of its own.
as mkdir -m 700 "$WORK/own"; echo "unix_socket_directories='$WORK/own'" | as tee -a "$WORK/vdb/postgresql.conf" >/dev/null
VDB_LISTEN="$WORK/.s.PGSQL.5702" VDB_SERVER="$WORK/own/.s.PGSQL.5702" VDB_SOCKET="$WORK/engine.sock" SOURCE_DSN="host=$WORK port=5701 user=vdb_service" "${VDB_BIN:-$KIT/../bin/harness}" >"$WORK/engine.log" 2>&1 & echo $! >"$WORK/engine.pid"
as "$PGBIN/pg_ctl" -w -D "$WORK/vdb" -o "-p 5702" -l "$WORK/vdb.log" start >/dev/null
own -d template1 <<S
CREATE FUNCTION pg_catalog.vdb_heap_handler(internal) RETURNS table_am_handler LANGUAGE c AS 'vdb';
CREATE FUNCTION pg_catalog.vdb_requests() RETURNS text LANGUAGE c AS 'vdb';
CREATE FUNCTION pg_catalog.vdb_load() RETURNS void LANGUAGE c AS 'vdb';
UPDATE pg_am SET amhandler = 'vdb_heap_handler(internal)'::regprocedure WHERE amname = 'heap';
S
echo "shared_preload_libraries='${PRELOAD:+$PRELOAD,}vdb'
session_preload_libraries='vdb_login'
max_locks_per_transaction=${LOCKS:-256}
vdb.socket='$WORK/engine.sock'" | as tee -a "$WORK/vdb/postgresql.conf" >/dev/null
as "$PGBIN/pg_ctl" -w -D "$WORK/vdb" -o "-p 5702" -l "$WORK/vdb.log" restart >/dev/null
own -c "CREATE DATABASE app"
own -d app -f "$KIT/schema.sql" -f "$KIT/../internal/schema/mirror.sql"      # the schema only: no row is copied
