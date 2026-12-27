#!/bin/bash
# Test 3 in full, with the Source checks of test 5 and the pipeline checks of test 7 on every VDB run. usage: stress-all.sh OUTDIR
# PARTS picks some of the parts, so that several can run side by side, each with its own WORK.
cd "$(dirname "$0")"; W=${WORK:-/tmp/s1run}; export WORK=$W; O=$1; mkdir -p "$O"; bad=0
wants() { [ -z "$PARTS" ] || [[ " $PARTS " == *" $1 "* ]]; }
part() { # name, clients' settings of the Go program, seconds, seeds: a fresh log per seed
  n=$1 e=$2 t=$3; shift 3; wants $n || return 0
  for s in "$@"; do env $e VDB_WATCH="$W/watch.jsonl" ./cluster.sh start; env SECS=$t ./stress.sh "$O/$n" vdb $s >/dev/null || bad=1
    sleep 0.5; python3 watch.py "$W/watch.jsonl" vdb_$s >"$O/$n/pipelines-$s.txt" || bad=1
    ./srclog.sh "$W/source.log" >>"$O/source-log.txt" || { echo "WRONG $n seed $s: VDB sent the Source something that is not a read"; bad=1; }; done
  cat "$O/$n"/vdb-*.txt >"$O/$n.txt"; cat "$O/$n"/pipelines-*.txt >"$O/$n-pipelines.txt"; rm -r "$O/$n"
  echo "$n: $# seeds of $t s, $(awk '/transactions done/{for(i=1;i<=NF;i++)if($i=="done"){s+=$(i+1);break}}END{print s}' "$O/$n.txt") transactions, $(grep -c 'WRONG' "$O/$n.txt") wrong, Source unchanged in $(grep -c 'Source data unchanged' "$O/$n.txt"); pipelines wrong: $(grep -c WRONG "$O/$n-pipelines.txt")"; }
{ part long A=1 6 $(seq 1 ${LONG:-20})
  part short A=1 1 $(seq 101 ${SHORT:-130})            # most rows are still untouched, so first changes meet
  # the parts above have handlers in the write pipelines, so rows go one by one; these go in batches
  part batches VDB_WATCH_EVENTS=1 6 $(seq 301 ${BATCH:-320})
  part small-batches-and-pages "VDB_WATCH_EVENTS=1 VDB_WRITE_BATCH=2 VDB_BATCH_ROWS=3" 4 $(seq 401 ${SMALL:-410})
  part whole-table-locks VDB_IDENTITY_LIMIT=3 3 $(seq 201 ${WHOLE:-210})
  echo "statements VDB sent to the Source in these runs: $(awk '{n[$2]+=$1}END{for(k in n)printf "%s=%d ",k,n[k]}' "$O/source-log.txt")"
  if wants plain; then
  ./cluster.sh start; SECS=6 ./stress.sh "$O/plain" plain $(seq 1 5) >"$O/plain.txt" || bad=1; rm -r "$O/plain"
  echo "plain PostgreSQL: 5 seeds of 6 s, $(awk '/transactions done/{for(i=1;i<=NF;i++)if($i=="done"){s+=$(i+1);break}}END{print s}' "$O/plain.txt") transactions, $(grep -c WRONG "$O/plain.txt") wrong"
  fi; exit $bad; } | tee "$O/summary.txt"
exit ${PIPESTATUS[0]}
