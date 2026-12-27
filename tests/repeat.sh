#!/bin/bash
# Runs PostgreSQL's isolation tests RUNS times: on plain PostgreSQL, on VDB with
# local tables (test 1) and on VDB with the starting rows in a Source (test 2).
# usage: repeat.sh OUTDIR [RUNS]. The million-row test (multiple-row-versions) runs once, apart.
cd "$(dirname "$0")"; O=$1; N=${2:-20}; mkdir -p "$O"
S=$(awk '/^test:/{print $2}' "$PGSRC/src/test/isolation/isolation_schedule" | grep -v multiple-row-versions)
local_() { for i in $(seq $N); do ./isolation.sh "$O/$1/$i" $2 "$S" >/dev/null; done
  cat "$O/$1"/*/summary.txt | sort | uniq -c | awk '{print $3"\t"$2"="$1}' | sort >"$O/$1.txt"; }
# test 2 leaves the specs' roles on both servers, so nothing else runs beside it and test 1 gets new ones
[ -n "$SKIP2" ] || KILL=60 JOBS=${JOBS:-10} ./isosource.py "$O/vdb-source" -n $N $S >"$O/vdb-source.txt" 2>&1
./cluster.sh start
JOBS=${JOBS:-5} local_ plain 5701 & JOBS=${JOBS:-5} local_ vdb-local 5702; wait
for k in plain vdb-local; do echo "$k: $(grep -c "ok=$N$" "$O/$k.txt") of $(echo "$S" | wc -l) tests match in all $N runs; others: $(grep -v "ok=$N$" "$O/$k.txt" | sort | tr '\t\n' '  ')"; done
echo "rows in a Source: $(cat "$O/vdb-source.txt")"
