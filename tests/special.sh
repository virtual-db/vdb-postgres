#!/bin/bash
# The named cases of doc 10 that no test of PostgreSQL's covers. usage: special.sh OUTDIR
# Restarts the cluster with other settings as it goes; every line says what was expected.
cd "$(dirname "$0")"; W=${WORK:-/tmp/s1run}; export WORK=$W LOCKS=64; O=$1; mkdir -p "$O"; bad=0
S="$PGBIN/psql -X -q -At -h $W -U postgres -p 5701"; V="$PGBIN/psql -X -q -At -h $W -U postgres -p 5702"
is() { if [ "$2" = "$3" ]; then echo "ok     $1: $2"; else echo "WRONG  $1: got '$2', expected '$3'"; bad=1; fi; }
fresh() { ./cluster.sh start; for x in "$S" "$V"; do $x -c "CREATE DATABASE sp"; $x -d sp -c "CREATE TABLE big (id int PRIMARY KEY, v int NOT NULL, s text)"; done
  $S -d sp -c "INSERT INTO big SELECT g, 1, CASE g WHEN 1 THEN 'secret' END FROM generate_series(1, $1) g"; $V -d sp -f ../internal/schema/mirror.sql; }
locks="SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND pid = pg_backend_pid()"
{
echo "== one transaction locks 30000 Source rows; the lock table has room for about 15000"
fresh 30000
is "rows locked" "$($V -d sp -c "BEGIN" -c "SELECT count(*) FROM (SELECT FROM big FOR UPDATE) x" -c "SELECT CASE WHEN ($locks) < 6000 THEN 'few locks' ELSE 'too many locks' END" 2>&1 | tr '\n' ' ')" "30000 few locks "
rm -f "$W/go"; (echo "BEGIN; SELECT count(*) FROM (SELECT FROM big FOR UPDATE) x;"; until [ -e "$W/go" ]; do sleep 0.05; done; echo "UPDATE big SET v = 10 WHERE id = 29999; COMMIT;") | $V -d sp >/dev/null &
for i in $(seq 200); do [ "$($V -d sp -c "SELECT count(*) FROM pg_stat_activity WHERE state = 'idle in transaction' AND query LIKE '%FOR UPDATE%'")" = 1 ] && break; sleep 0.05; done
is "another client's change of row 29999 waits" "$($V -d sp -c "SET lock_timeout = '200ms'" -c "UPDATE big SET v = v + 1 WHERE id = 29999" 2>&1)" "ERROR:  canceling statement due to lock timeout"
(sleep 0.3; touch "$W/go") &
is "then it adds to the first one's change" "$($V -d sp -c "UPDATE big SET v = v + 1 WHERE id = 29999 RETURNING v")" 11; wait
echo "== somebody holds one row: locking all of them waits for that row"
(echo "BEGIN; UPDATE big SET v = 5 WHERE id = 15000;"; sleep 2; echo "COMMIT;") | $V -d sp & sleep 0.5
is "all rows changed after the wait" "$($V -d sp -c "UPDATE big SET v = v + 1 WHERE id BETWEEN 10000 AND 20000" -c "SELECT v FROM big WHERE id = 15000" -c "SELECT sum(v) FROM big WHERE id BETWEEN 10000 AND 20000")" "6
20006"; wait
echo "== the same without a limit, to show what the limit prevents"
VDB_IDENTITY_LIMIT=100000000 fresh 30000
is "rows locked" "$($V -d sp -c "BEGIN" -c "SELECT count(*) FROM (SELECT FROM big FOR UPDATE) x" 2>&1 | head -1)" "ERROR:  out of shared memory"
echo "== a statement stopped inside a transaction"
fresh 30000
is "the transaction goes on, on the same view of the Source" "$( (echo "BEGIN ISOLATION LEVEL REPEATABLE READ; SELECT sum(v) FROM big; UPDATE big SET v = 7 WHERE id = 5; SAVEPOINT a; SET LOCAL statement_timeout = 40; UPDATE big SET v = v + 1; ROLLBACK TO a; SET LOCAL statement_timeout = 0;"; sleep 1.5; echo "SELECT sum(v) FROM big; SELECT v FROM big WHERE id = 5; COMMIT;") | $V -d sp 2>&1 & sleep 1; $S -d sp -c "UPDATE big SET v = 100 WHERE id = 6"; wait)" "30000
ERROR:  canceling statement due to statement timeout
30006
7"
is "the next transaction sees both" "$($V -d sp -c "SELECT sum(v) FROM big")" 30105
echo "== what each pipeline gets, for one session"
VDB_WATCH=$W/watch.jsonl fresh 5
: >"$W/watch.jsonl"
$V -d sp >"$O/pipelines-client.txt" 2>&1 <<'Q'
SELECT * FROM big WHERE id < 3 ORDER BY id;
UPDATE big SET v = 2 WHERE id = 1;
SELECT * FROM big WHERE id < 3 ORDER BY id;
UPDATE big SET v = 3 WHERE id = 1;
BEGIN; INSERT INTO big VALUES (9, 9); SAVEPOINT a; DELETE FROM big WHERE id = 2; ROLLBACK TO a; COMMIT;
BEGIN; DELETE FROM big WHERE id = 3; ROLLBACK;
INSERT INTO big VALUES (4, 4);
TRUNCATE big;
Q
sleep 0.3
python3 -c "
import json,sys
for l in open(sys.argv[1]):
    l = l.strip('\0\n')
    if not l: continue
    d = json.loads(l); p = d['payload']
    if not d['at'].endswith('.emit'): continue
    print(d['at'][4:-5], *[json.dumps(r) for r in p.get('Rows') or [] if isinstance(p.get('Rows'), list)], json.dumps(p['New']) if 'New' in p else '', ('of row ' + (p['Old']['SourceKey'] or p['Old']['PK']['Image'])) if 'Old' in p else '', p.get('Savepoint') and 'to a savepoint' or '')
" "$W/watch.jsonl" | sed 's/ *$//' >"$O/pipelines.txt"
diff pipelines.expected "$O/pipelines.txt" >"$O/pipelines.diff" && echo "ok     every pipeline ran once per row, in order ($(wc -l <pipelines.expected) runs)" || { echo "WRONG  pipelines differ from pipelines.expected"; cat "$O/pipelines.diff"; bad=1; }
echo "== a handler changes what passes: secret becomes masked, raw becomes cooked"
VDB_WATCH=$W/watch.jsonl VDB_REWRITE=1 fresh 5
is "a read" "$($V -d sp -c "SELECT s FROM big WHERE id = 1")" masked
is "a write" "$($V -d sp -c "UPDATE big SET s = 'raw' WHERE id = 2; INSERT INTO big VALUES (9, 9, 'raw raw')" -c "SELECT s FROM big WHERE id IN (2, 9) ORDER BY id" | tr '\n' ' ')" "cooked cooked cooked "
is "the Source" "$($S -d sp -c "SELECT s FROM big WHERE id = 1")" secret
for x in "$S" "$V"; do $x -d sp -c "CREATE TABLE uniq (id int PRIMARY KEY, s text UNIQUE)"; done
$S -d sp -c "INSERT INTO uniq VALUES (1, 'cooked'), (2, 'b')"; $V -d sp -f ../internal/schema/mirror.sql 2>/dev/null
dup='ERROR:  duplicate key value violates unique constraint "uniq_s_key"'
is "a new row whose key a handler made equal to one on the Source" "$($V -d sp -c "INSERT INTO uniq VALUES (3, 'raw')" 2>&1 | head -1)" "$dup"
is "a changed row, the same" "$($V -d sp -c "UPDATE uniq SET s = 'raw' WHERE id = 2" 2>&1 | head -1)" "$dup"
echo "== the planner's statistics come from the Source, and ANALYZE keeps them while VDB holds only a few changed rows"
fresh 30000
$S -d sp -c "UPDATE big SET v = CASE WHEN id % 100 = 0 THEN id ELSE 7 END, s = 'x' || id % 10" -c "VACUUM ANALYZE big"
stats="SELECT md5(string_agg(s::text, ',' ORDER BY attname)) FROM pg_stats s WHERE tablename = 'big'"
rows() { $V -d sp -c "EXPLAIN SELECT * FROM big WHERE $1" | sed -E 's/.* rows=([0-9]+) .*/\1/;q'; }
near() { if [ "$2" -ge "$3" ] && [ "$2" -le "$4" ]; then echo "ok     $1: between $3 and $4"; else echo "WRONG  $1: got $2, expected $3 to $4"; bad=1; fi; }
./copy-statistics.sh sp; was=$($S -d sp -c "$stats")
is "the same statistics" "$($V -d sp -c "$stats")" "$was"
near "rows the planner expects, all" "$(rows true)" 29900 30100
near "rows the planner expects for the common value" "$(rows 'v = 7')" 29000 30000
near "rows the planner expects for a rare one" "$(rows 'v = 500')" 1 50
$V -d sp -c "UPDATE big SET v = 8 WHERE id <= 100" -c "ANALYZE big"; is "after ANALYZE" "$($V -d sp -c "$stats")" "$was"
$V -d sp -c "VACUUM ANALYZE"; is "after VACUUM ANALYZE of everything" "$($V -d sp -c "$stats")" "$was"
$V -c "ALTER SYSTEM SET autovacuum = on" -c "ALTER SYSTEM SET autovacuum_naptime = '1s'" -c "ALTER SYSTEM SET autovacuum_analyze_scale_factor = 0" -c "SELECT pg_reload_conf()" >/dev/null
$V -d sp -c "UPDATE big SET v = 9 WHERE id <= 200"
for i in $(seq 100); do n=$($V -d sp -c "SELECT autoanalyze_count FROM pg_stat_user_tables WHERE relname = 'big'"); [ "$n" -gt 0 ] && break; sleep 0.2; done
is "autovacuum has analyzed the table" "$([ "$n" -gt 0 ] && echo yes)" yes; is "and kept the statistics" "$($V -d sp -c "$stats")" "$was"
$V -c "ALTER SYSTEM SET autovacuum = off" -c "SELECT pg_reload_conf()" >/dev/null; sleep 1.5
near "rows the planner still expects" "$(rows true)" 29900 31000
$V -d sp -c "UPDATE big SET v = 11" -c "ANALYZE big"; near "rows with the new value, once VDB holds most of the table" "$(rows 'v = 11')" 29000 70000
$V -d sp -c "TRUNCATE big" -c "INSERT INTO big SELECT g, 12 FROM generate_series(1, 500) g" -c "ANALYZE big"; near "rows after TRUNCATE and 500 new ones" "$(rows 'v = 12')" 490 510
} 2>&1 | tee "$O/special.txt"
grep -q WRONG "$O/special.txt" && exit 1 || exit 0
