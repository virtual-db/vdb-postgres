#!/bin/bash
# Copies the Source's planner statistics into VDB, as VDB's service account. Run after the schema copy and mirror.sql:
# they are part of the schema copy, because VDB itself holds only changed rows. It writes nothing on the Source.
# usage: copy-statistics.sh DATABASE [DATABASE IN VDB]
set -euo pipefail; W=${WORK:-/tmp/s1run}; A=(-h "$W" -d "$1")
"$PGBIN/pg_dump" --statistics-only -p 5701 -U vdb_service "${A[@]}" | "$PGBIN/psql" -X -q -v ON_ERROR_STOP=1 -h "$W" -p 5702 -U postgres -d "${2:-$1}" >/dev/null
