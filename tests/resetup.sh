#!/bin/bash
# Runs a spec's setup on the Source and copies the schema to VDB, before every
# permutation. Called by VDB's server from the spec: resetup.sh DIR DB
cd "$1"; set -e; export PGOPTIONS="-c lc_messages=C -c client_min_messages=error" LD_LIBRARY_PATH= PGTZ=PST8PDT PGDATESTYLE="Postgres, MDY"
P="$PGBIN/psql -X -q -v ON_ERROR_STOP=1 -h $WORK -U postgres -d $2"
E="DO \$\$ DECLARE n text; BEGIN FOR n IN SELECT nspname FROM pg_namespace WHERE nspname !~ '^pg_' AND nspname NOT IN ('information_schema','vdb') LOOP EXECUTE format('DROP SCHEMA %I CASCADE', n); END LOOP; END \$\$; CREATE SCHEMA public; GRANT ALL ON SCHEMA public TO PUBLIC"
Q="SELECT format('SELECT setval(%L, %s);', quote_ident(schemaname) || '.' || quote_ident(sequencename), last_value) FROM pg_sequences WHERE last_value IS NOT NULL"
{ if [ -f "$2.ran" ]; then $P -p 5701 -c "$E"; fi
  $P -p 5702 -c "$E"
  $P -p 5701 -f "$2.up"
  touch "$2.ran"
  [ -f "$2.schema" ] || $PGBIN/pg_dump -h $WORK -p 5701 -U postgres --schema-only "$2" >"$2.schema"
  $P -p 5701 -At -c "$Q" >"$2.seq"
  $P -p 5702 -f "$2.schema" -f "$2.seq" -f "$KIT/../internal/schema/mirror.sql"; } >"$2.log" 2>&1
