#!/bin/bash
# Runs compare.sql on plain PostgreSQL and on VDB and diffs the output.
: "${PGBIN:?}"; cd "$(dirname "$0")"; W=${WORK:-/tmp/s1run}; O=${1:-results}; mkdir -p "$O"
timeout 60 $PGBIN/psql -X -a -h $W -U postgres -p 5701 -d oracle -f compare.sql >"$O/plain.txt" 2>&1 &
timeout 60 $PGBIN/psql -X -a -h $W -U postgres -p 5702 -d app -f compare.sql >"$O/vdb.txt" 2>&1 & wait
sed -i "/^LOCATION:/d" "$O/plain.txt" "$O/vdb.txt"   # C file and line of an error
diff "$O/plain.txt" "$O/vdb.txt" >"$O/compare.diff" && echo "compare: identical ($(wc -l <"$O/plain.txt") lines)" || { echo "compare: DIFFERENT"; head -${LINES_MAX:-60} "$O/compare.diff"; }
