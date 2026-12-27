#!/bin/bash
# Runs keys.sql on plain PostgreSQL and on VDB, with the starting rows in the Source, and diffs the output.
: "${PGBIN:?}"; cd "$(dirname "$0")"; W=${WORK:-/tmp/s1run}; O=${1:-results}; mkdir -p "$O"
P() { "$PGBIN/psql" -X -q -v ON_ERROR_STOP=1 -h "$W" -U postgres "$@"; }
for db in app oracle; do P -p 5701 -d $db -f keys-source.sql \
  -c "INSERT INTO k SELECT i, 100 + i, i, (i + 1) / 2, i = 2, 'Name' || i, nullif(i, 1), 'source' FROM generate_series(1, 10) i" \
  -c "INSERT INTO rn SELECT i, i % 10, i * 2, 'r' || i FROM generate_series(1, 500) i; INSERT INTO bare DEFAULT VALUES; INSERT INTO bare DEFAULT VALUES; INSERT INTO bt SELECT i, i FROM generate_series(1, 20000) i; INSERT INTO rk SELECT i % 5, 'k' || i % 5 FROM generate_series(1, 20) i; INSERT INTO rp SELECT i, i FROM generate_series(1, 20) i" \
  -c "INSERT INTO ty SELECT 1, 'b' || i, 'c' || i, i, ARRAY[i, i], CASE i WHEN 1 THEN 'it''s' ELSE '\"{,}' || chr(92) END FROM generate_series(1, 2) i" \
  -c "INSERT INTO ch SELECT i, nullif(i % 40, 7), 'q' || i % 3, i % 100 + 0.50, '2026-01-01'::date + i % 50 FROM generate_series(1, 40000) i" -c "INSERT INTO f SELECT i, nullif(i % 10, 3), i * 1000000000::bigint, i / 4.0, CASE i % 5 WHEN 0 THEN NULL WHEN 1 THEN 'it''s ' || i WHEN 2 THEN 'a\\_b%' || i WHEN 3 THEN 'Ünï' || i ELSE '' END, 'c' || i % 7, 'v' || i % 9, '2026-01-01'::date + i % 60, '2026-01-01Z'::timestamptz + i * interval '1 hour', '2026-01-01'::timestamp + i * interval '1 hour', CASE i % 3 WHEN 0 THEN true WHEN 1 THEN false END, CASE i % 11 WHEN 0 THEN 'NaN' ELSE i / 8.0 END, md5(i::text)::uuid, repeat('x', i) FROM generate_series(1, 3000) i" -c "INSERT INTO nk SELECT i % 5, 'n' || i % 3 FROM generate_series(1, 300) i" -c "INSERT INTO nm SELECT 'name ' || i, i FROM generate_series(1, 5) i" -c "INSERT INTO ty2 SELECT i, i FROM generate_series(1, 20000) i" -c "INSERT INTO pt VALUES (1, 1), (2, 2), (3, 3), (4, 4)"; done
P -h "$W/own" -p 5702 -d app -f keys-source.sql -f ../internal/schema/mirror.sql
timeout "${LIMIT:-180}" "$PGBIN/psql" -X -a -h "$W" -U postgres -p 5701 -d oracle -f keys.sql >"$O/keys-plain.txt" 2>&1
timeout "${LIMIT:-180}" "$PGBIN/psql" -X -a -h "$W" -U postgres -p 5702 -d app -f keys.sql >"$O/keys-vdb.txt" 2>&1
sed -i "/^LOCATION:/d" "$O/keys-plain.txt" "$O/keys-vdb.txt"
if diff "$O/keys-plain.txt" "$O/keys-vdb.txt" >"$O/keys.diff"; then echo "keys: identical ($(wc -l <"$O/keys-plain.txt") lines)"; else echo "keys: DIFFERENT"; head -60 "$O/keys.diff"; exit 1; fi
