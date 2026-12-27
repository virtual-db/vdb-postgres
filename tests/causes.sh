#!/bin/bash
# Shows why some SERIALIZABLE tests report more serialization errors than plain
# PostgreSQL. usage: causes.sh OUTDIR
cd "$(dirname "$0")"; W=${WORK:-/tmp/s1run}; O=$1; mkdir -p "$O"
S="$PGBIN/psql -X -q -At -h $W -U postgres -p 5701"; V="$PGBIN/psql -X -q -At -h $W -U postgres -p 5702"
for x in "$S" "$V"; do $x -c "DROP DATABASE IF EXISTS causes WITH (FORCE)" -c "CREATE DATABASE causes" 2>/dev/null
  $x -d causes -c "CREATE TABLE a (id int PRIMARY KEY, v int); CREATE TABLE b (LIKE a INCLUDING ALL); CREATE TABLE h (id int, v int); CREATE INDEX ON h USING hash (id); CREATE TABLE g (id int, p point); CREATE INDEX ON g USING gist (p)"; done
$S -d causes -c "INSERT INTO a SELECT g, 0 FROM generate_series(1, 3000) g; INSERT INTO b SELECT * FROM a; INSERT INTO h SELECT * FROM a; INSERT INTO g SELECT id, point(id, id) FROM a"
$V -h "$W/own" -d causes -f ../internal/schema/mirror.sql
# two transactions read rows 1 and 3000 of T by key; the first changes row 3000, the second row 1 (read-only-anomaly-2)
pair() { (echo "BEGIN ISOLATION LEVEL SERIALIZABLE; SELECT v FROM $1 WHERE id = 1; SELECT v FROM $1 WHERE id = 3000;"; sleep 1; echo "UPDATE $1 SET v = 1 WHERE id = 1; COMMIT;") | $V -d causes 2>&1 | grep ERROR >"$O/pair.$1" & sleep 0.4
  (echo "BEGIN ISOLATION LEVEL SERIALIZABLE; SELECT v FROM $1 WHERE id = 3000; UPDATE $1 SET v = 1 WHERE id = 3000;"
   echo "SELECT 'locks while the index of $1 $2: ' || string_agg(DISTINCT relation::regclass || ' (' || locktype || ')', ', ') FROM pg_locks WHERE mode = 'SIReadLock' AND pid = pg_backend_pid(); COMMIT;") | $V -d causes | grep locks; wait
  [ -s "$O/pair.$1" ] && cat "$O/pair.$1" || echo "no serialization error"; rm "$O/pair.$1"; }
{ $V -d causes -c "UPDATE b SET v = 0 WHERE id BETWEEN 2 AND 2999"     # b's index in VDB now has many pages, a's is empty
pair a "in VDB is still empty"
pair b "in VDB has many pages"
echo "a table with only a hash index, and one with only a GiST index: VDB reads Source rows through B-tree indexes only"
$V -d causes -c "SET enable_seqscan = off" -c "BEGIN ISOLATION LEVEL SERIALIZABLE" -c "EXPLAIN (COSTS OFF) SELECT v FROM h WHERE id = 5" -c "SELECT v FROM h WHERE id = 5" -c "EXPLAIN (COSTS OFF) SELECT id FROM g WHERE p <@ box '(1,1),(2,2)'" -c "SELECT id FROM g WHERE p <@ box '(1,1),(2,2)'" -c "SELECT relation::regclass, locktype FROM pg_locks WHERE mode = 'SIReadLock' AND pid = pg_backend_pid() AND locktype = 'relation'"
} 2>&1 | tee "$O/causes.txt"
