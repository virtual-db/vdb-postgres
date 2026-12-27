#!/bin/bash
# joins, filters, counts, single rows, large updates and deletes, on plain PostgreSQL and on VDB, one client.
# PostgreSQL must be a normal build, without assertions. Every answer is compared with plain PostgreSQL's.
# PGBIN=<PostgreSQL 18 bin> ./reads.sh OUTDIR [ROWS] [RUNS]     REPO=<another checkout of vdb-postgres, built> measures that one
set -euo pipefail; : "${PGBIN:?}"; mkdir -p "$1"; O=$(cd "$1"; pwd) N=${2:-100000} RUNS=${3:-5}; cd "${REPO:-$(dirname "$0")/..}/tests"
export WORK=${WORK:-/tmp/s3run} SOURCE_LOG=none; ./cluster.sh start >/dev/null; T=$(mktemp -d)
S="$PGBIN/psql -X -q -At -v ON_ERROR_STOP=1 -h $WORK -U postgres"
D="CREATE TABLE t (id int PRIMARY KEY, a int NOT NULL, b text NOT NULL, c timestamptz); CREATE INDEX t_a ON t (a); CREATE TABLE o (id int PRIMARY KEY, t_id int NOT NULL, amount numeric NOT NULL); CREATE INDEX o_t ON o (t_id)"
$S -p 5701 -c "CREATE DATABASE plain"
for d in app plain; do $S -p 5701 -d $d -c "$D" -c "INSERT INTO t SELECT i, i % 1000, 'name of row number ' || i, '2026-01-01Z'::timestamptz + i * interval '1 minute' FROM generate_series(1, $N) i" \
  -c "INSERT INTO o SELECT i, 1 + (i * 7919::bigint) % $N, i % 500 + 0.25 FROM generate_series(1, $N) i" -c "VACUUM ANALYZE"; done
$S -h "$WORK/own" -p 5702 -d app -c "$D" -f ../internal/schema/mirror.sql 2>/dev/null
[ ! -x ./copy-statistics.sh ] || ./copy-statistics.sh app # an older checkout has none
echo "statement,system,ms" >"$O/raw-$N.csv"
one() { # name, settings, statement: once to warm up, then RUNS times, timed by psql
  for s in plain vdb; do p=5701 d=plain; [ $s = plain ] || { p=5702 d=app; }
    { echo "SET max_parallel_workers_per_gather = 0; SELECT count(*) FROM t WHERE id = 1; $2 $3"; echo '\timing on'; for i in $(seq "${4:-$RUNS}"); do echo "$3"; done; } | $S -p $p -d $d >"$T/$s"
    awk -v n="$1" -v s=$s '/^Time:/{print "\"" n "\"," s "," $2}' "$T/$s" >>"$O/raw-$N.csv"; done
  cmp -s <(grep -v ^Time "$T/plain") <(grep -v ^Time "$T/vdb") || { echo "DIFFERENT ANSWER: $1"; exit 1; }; echo "$1: same answer"; }
mb() { awk -v w=$1 '$1 == w ":" {print int($2/1024)}' "/proc/$(cat "$WORK/engine.pid")/status"; }
L="SET enable_hashjoin = off; SET enable_mergejoin = off;" H="SET enable_nestloop = off; SET enable_mergejoin = off;"
J="SELECT count(*), sum(o.amount) FROM t JOIN o ON o.t_id = t.id"
{
one "Join, 1,000 lookups" "$L" "SELECT sum(t.a) FROM generate_series(1, 1000) g JOIN t ON t.id = g * ($N / 1000);"
one "Join, the planner's choice" "" "$J WHERE t.a = 7;"
one "Join of both whole tables" "" "$J;"
one "count(*)" "" "SELECT count(*) FROM t;"
one "Sum of a column" "" "SELECT sum(a) FROM t;"
one "GROUP BY" "" "SELECT a % 10, count(*) FROM t GROUP BY 1 ORDER BY 1;"
one "Filter without an index, 1% of the rows" "" "SELECT count(*), max(a) FROM t WHERE b LIKE '%77%' AND a < 500;"
one "Filter on a date, 44,640 rows" "" "SELECT count(*), max(a) FROM t WHERE c <= '2026-02-01Z';"
one "The last 10 by key" "" "SELECT id, b FROM t ORDER BY id DESC LIMIT 10;"
one "One row by key" "" "SELECT b FROM t WHERE id = 77;" 500
one "UPDATE one row and commit" "" "UPDATE t SET a = a WHERE id = 78;" 500
echo 5 >"/proc/$(cat "$WORK/engine.pid")/clear_refs" 2>/dev/null || true
one "UPDATE 20% of the rows through a hash join" "$H" "\\timing off
BEGIN;
\\timing on
UPDATE t SET b = t.b || '.' FROM (SELECT g * 5 AS id FROM generate_series(1, $N / 5) g) x WHERE x.id = t.id;
\\timing off
ROLLBACK;" 2 # and the first time
undone() { one "$1" "" "\\timing off
BEGIN; ${3:-}
\\timing on
$2
\\timing off
ROLLBACK;" 2; }
a=$(mb VmRSS); sleep 10; echo "memory of the Go program: at most $(mb VmHWM) MB during these updates, $a MB after the last one, $(mb VmRSS) MB ten seconds later"
undone "DELETE 5%, a condition the Source answers" "DELETE FROM t WHERE id % 20 = 1;"
undone "DELETE 5%, a condition VDB must answer" "DELETE FROM t WHERE abs(id) % 20 = 2;"
undone "UPDATE 5%, a condition VDB must answer" "UPDATE t SET a = a + 1 WHERE abs(id) % 20 = 3;"
undone "UPDATE every row" "UPDATE t SET a = a + 1;"
one "UPDATE every row, after a VACUUM" "" "\\timing off
VACUUM;
BEGIN;
\\timing on
UPDATE t SET a = a + 1;
\\timing off
ROLLBACK;" 2
undone "DELETE every row" "DELETE FROM t;"
undone "DELETE every row, 1,000 of them changed before" "DELETE FROM t;" "UPDATE t SET a = a WHERE id <= 1000;"
undone "Sum of a column after a DELETE of every row" "SELECT sum(a) FROM t;" "DELETE FROM t;"
undone "INSERT as many rows after a DELETE of every row" "INSERT INTO t SELECT i, i % 1000, 'name of row number ' || i, NULL FROM generate_series(1, $N) i;" "DELETE FROM t;"
echo "$($S -p 5702 -d app -c "SELECT vdb_requests()")"
} 2>&1 | tee "$O/log-$N.txt"
./cluster.sh stop; rm -r "$T"
