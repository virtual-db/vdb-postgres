#!/bin/bash
# Test 1: PostgreSQL's own isolation tests, tables created by the client.
# isolation.sh OUTDIR [port] ["spec spec ..."]
: "${PGBIN:?}" "${PGSRC:?PostgreSQL source tree}"; cd "$(dirname "$0")"
W=${WORK:-/tmp/s1run}; O=$(mkdir -p "$1"; cd "$1"; pwd); PORT=${2:-5702}; I=$PGSRC/src/test/isolation; mkdir -p "$O"
make -s -C "$I" >/dev/null 2>&1
grep -E '^test: ' "$I/isolation_schedule" | cut -d' ' -f2 >"$O/schedule"
[ -n "$3" ] && echo "$3" | tr ' ' '\n' >"$O/schedule"
P="$PGBIN/psql -X -q -h $W -U postgres -p $PORT"
one() { # each spec in its own database, so several can run at once
  t=$1; d=iso_$t; [ $t = intra-grant-inplace-db ] && d=isolation_regression   # the spec names it
  $P -c "DROP DATABASE IF EXISTS \"$d\"" -c "CREATE DATABASE \"$d\"" >/dev/null 2>&1
  PGAPPNAME="isolation/$t" PGDATESTYLE="Postgres, MDY" PGTZ=PST8PDT PGISOLATIONTIMEOUT=${LIMIT:-20} PGOPTIONS="-c lc_messages=C" timeout ${KILL:-180} "$I/isolationtester" "host=$W port=$PORT user=postgres dbname='$d'" <"$I/specs/$t.spec" >"$O/out/$t.out" 2>&1; rc=$?
  for e in "$I/expected/$t.out" "$I/expected/${t}"_[0-9].out; do [ -f "$e" ] && diff -q "$e" "$O/out/$t.out" >/dev/null && { echo "ok $t"; return; }; done
  echo "FAIL $t rc=$rc"
}
export -f one; export PORT P I O W PGBIN LIMIT KILL; rm -rf "$O/out"; mkdir -p "$O/out"
xargs -P ${JOBS:-6} -I{} bash -c 'one {}' <"$O/schedule" | sort >"$O/summary.txt"
echo "$(grep -c ^ok "$O/summary.txt") of $(wc -l <"$O/summary.txt") match"; grep ^FAIL "$O/summary.txt" | tr '\n' ';'; echo
