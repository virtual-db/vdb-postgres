#!/bin/bash
# Test 5: what VDB's service account ran on the Source, by kind. Anything but a read fails.
# The SETs are for VDB's own connection: how its queries are planned, and that they read in the order on disk.
# usage: srclog.sh LOG...   ("-- ping" is the driver asking whether the connection lives: an empty statement)
grep -h " vdb_service@" "$@" | grep -E "LOG:  (statement|execute)" | sed -E 's/^.*LOG:  (statement|execute [^:]*): //' | tr ';' '\n' | sed -E 's/^ +//; /^$/d' | awk '{print toupper($1)}' | sort | uniq -c
grep -h " vdb_service@" "$@" | grep -E "LOG:  (statement|execute)" | sed -E 's/^.*LOG:  (statement|execute [^:]*): //' | tr ';' '\n' | sed -E 's/^ +//; /^$/d' | grep -vE "^(SELECT|-- ping|BEGIN ISOLATION LEVEL REPEATABLE READ, READ ONLY|SAVEPOINT v|RELEASE v|ROLLBACK TO v|ROLLBACK|DECLARE vdb_c[0-9]+ NO SCROLL CURSOR FOR SELECT|FETCH [0-9]+ FROM vdb_c[0-9]+|CLOSE vdb_c[0-9]+)( |$)|^SET (cursor_tuple_fraction = 1|synchronize_seqscans = off|LOCAL enable_indexscan = (on|off))$" | head -5 | sed 's/^/NOT A READ: /' | grep . && exit 1 || exit 0
