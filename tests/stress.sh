#!/bin/bash
# Test 3. usage: stress.sh OUTDIR vdb|plain SEED... Every seed gets its own database;
# for VDB the starting rows are in the Source only.
cd "$(dirname "$0")"; W=${WORK:-/tmp/s1run}; O=$1 K=$2; shift 2; mkdir -p "$O"
P="$PGBIN/psql -X -q -v ON_ERROR_STOP=1 -h $W -U postgres"; bad=0
sum="SELECT md5(string_agg(x, '|' ORDER BY x)) FROM (SELECT 'acct' || acct x FROM acct UNION ALL SELECT 'hits' || hits FROM hits UNION ALL SELECT 'parent' || parent FROM parent UNION ALL SELECT 'child' || child FROM child UNION ALL SELECT 'pet' || pet FROM pet UNION ALL SELECT 'usr' || usr FROM usr UNION ALL SELECT 'job' || job FROM job UNION ALL SELECT 'doc' || doc FROM doc$(for i in $(seq 12); do echo " UNION ALL SELECT 'slot$i' || s FROM slot_$i s"; done)) q"
for s in "$@"; do
  db=${K}_$s
  $P -p 5701 -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" -c "CREATE DATABASE $db" 2>/dev/null; $P -p 5701 -d $db -f stress.sql -f stress-data.sql
  port=5701
  if [ $K = vdb ]; then
    port=5702; before=$($P -At -p 5701 -d $db -c "$sum")
    $P -p 5702 -c "DROP DATABASE IF EXISTS $db WITH (FORCE)" -c "CREATE DATABASE $db" 2>/dev/null; $P -h $W/own -p 5702 -d $db -f stress.sql -f ../internal/schema/mirror.sql
    $P -p 5702 -d $db -c "SELECT setval('child_id_seq', 50)" >/dev/null
  fi
  ../bin/stress -dsn "host=$W port=$port user=postgres dbname=$db" -seed $s -time ${SECS:-6}s >"$O/$K-$s.txt" 2>&1 || bad=1
  if [ $K = vdb ]; then [ "$before" = "$($P -At -p 5701 -d $db -c "$sum")" ] && echo "  Source data unchanged" >>"$O/$K-$s.txt" || { echo "  WRONG Source data changed" >>"$O/$K-$s.txt"; bad=1; }; fi
  cat "$O/$K-$s.txt"
done; exit $bad
