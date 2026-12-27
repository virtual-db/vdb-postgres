#!/usr/bin/env python3
"""Test 7: checks what the handlers of engine/watch.go saw during a run.
1. every pipeline ran whole: its three points once each, in order. vdb-core hands
   events over in the background, so they are matched apart from the points: each
   of these pipelines gave its event once. A pipeline whose work failed stops
   before its last point and must be followed by a rollback
2. every transaction began once, ended once at most, and wrote only in between
   (with nothing left to commit after a rollback to a savepoint, vdb-core runs
   no commit pipeline)
3. the committed changes handed to handlers, replayed over the Source's rows,
   give exactly the rows VDB has at the end (tables with a primary key)
With VDB_WATCH_EVENTS the log holds events only, and 3 is what is checked.
usage: watch.py LOG DATABASE"""
import base64, collections, json, os, subprocess, sys
W, B = os.environ.get("WORK", "/tmp/s1run"), os.environ["PGBIN"]
log, db = sys.argv[1:3]
PK = {"acct": 1, "hits": 1, "parent": 1, "child": 1, "usr": 1, "job": 1, "doc": 2, **{f"slot_{i}": 1 for i in range(1, 13)}}
MID = {"vdb.transaction.begin": "authorize", "vdb.records.source": "transform", "vdb.records.merged": "transform"}
EVENT = {"vdb.transaction.begin": "vdb.transaction.started", "vdb.transaction.commit": "vdb.transaction.committed", "vdb.transaction.rollback": "vdb.transaction.rolledback",
         "vdb.write.insert": "vdb.record.inserted", "vdb.write.update": "vdb.record.updated", "vdb.write.delete": "vdb.record.deleted", "vdb.write.truncate": "vdb.table.truncated"}
wrong, runs, conns, names, changes = [], collections.Counter(), collections.defaultdict(list), {}, []
for l in open(log):
    d = json.loads(l); p = d["payload"]; conns[d["conn"]].append((d["at"], p))
    if "TableID" in p: names[p["TableID"]] = p["Table"]
    if d["at"] == "event vdb.transaction.committed": changes.append(p["Change"])
events = short = 0
points = any(not at.startswith("event ") for calls in conns.values() for at, _ in calls)
for c, calls in conns.items():
    i, open_, due = 0, False, collections.defaultdict(list)
    seen = collections.defaultdict(list)
    for at, p in calls:
        if at.startswith("event "): seen[at[6:]].append(p)
    calls = [x for x in calls if not x[0].startswith("event ")]
    while i < len(calls):
        pipe, pt = calls[i][0].rsplit(".", 1)
        want = [f"{pipe}.build_context", f"{pipe}.{MID.get(pipe, 'apply')}", f"{pipe}.emit"]
        got = [x[0] for x in calls[i:i + len(want)]]
        if got != want and got[:2] == want[:2] and got[2:] == ["vdb.transaction.rollback.build_context"]:
            short += 1; i += 2; continue
        if got != want:
            wrong.append(f"connection {c}: {got} instead of {want}"); i += 1; continue
        runs[pipe] += 1
        if pipe in EVENT: due[EVENT[pipe]].append(calls[i + 2][1])
        if pipe == "vdb.transaction.begin":
            if open_ == "wrote": wrong.append(f"connection {c}: a transaction that wrote never ended")
            open_ = "began"
        elif pipe.startswith("vdb.write"):
            if not open_: wrong.append(f"connection {c}: a write outside a transaction")
            open_ = "wrote"
        elif pipe == "vdb.transaction.commit" or pipe == "vdb.transaction.rollback" and not calls[i][1].get("Savepoint"):
            if not open_: wrong.append(f"connection {c}: {pipe} without a transaction")
            open_ = False
        elif pipe == "vdb.transaction.rollback" and open_ == "wrote": open_ = "undone"
        i += len(want)
    events += sum(map(len, seen.values()))
    for e in due.keys() | seen.keys() if points else ():
        if sorted(map(str, due[e])) != sorted(map(str, seen[e])): wrong.append(f"connection {c}: {len(seen[e])} {e} events for {len(due[e])} pipeline runs, or other contents")
def rows(port):
    out = {}
    for t, n in PK.items():
        r = subprocess.run([f"{B}/psql", "-X", "-At", "-F", "\x1f", "-P", "null=\x02", "-h", W, "-p", port, "-U", "postgres", "-d", db, "-c", f"SELECT * FROM {t}"], capture_output=True, text=True, check=True)
        out[t] = {tuple(v[:n]): v for v in (l.split("\x1f") for l in r.stdout.splitlines())}
    return out
def image(b):
    b, k = base64.b64decode(b), []
    while b: n = int.from_bytes(b[:4], "big"); k.append(b[4:4 + n].decode()); b = b[4 + n:]
    return tuple(k)
state = rows("5701"); n = 0
of_source = {t: set(state[t]) for t in PK}   # nobody has changed them yet
for ch in sorted(changes, key=lambda c: c["Seq"]):
    # A TRUNCATE or a DELETE of every row hides the Source. Rows that VDB stores, some
    # perhaps new and of another client, stay unless the change set removes them.
    for i in ch.get("Truncate") or []:
        t = names.get(i, "").split(".")[-1]
        if t in PK:
            for k in of_source[t]: state[t].pop(k, None)
            of_source[t] = set()
    for r in ch["Touched"] or []:   # Source rows that count no more
        k = base64.b64decode(r["Key"]); t = names.get(r["Table"], "").split(".")[-1]
        if t in PK and k[:1] == b"k": n += 1; i = image(base64.b64encode(k[1:])); state[t].pop(i, None); of_source[t].discard(i)
    for r in ch["Rows"] or []:
        t = names.get(r["Table"], "").split(".")[-1]
        if t not in PK: continue
        n += 1; k = image(r["Image"]); of_source[t].discard(k)
        if r["Row"] is None: state[t].pop(k, None)
        else: state[t][k] = ["\x02" if v is None else v for v in r["Row"]]
last = rows("5702")
for t in PK:
    d = [k for k in state[t].keys() | last[t].keys() if state[t].get(k) != last[t].get(k)]
    if d: wrong.append(f"{t}: {len(d)} rows differ after replay, e.g. " + "; ".join(f"{k}: replay {state[t].get(k)} VDB {last[t].get(k)}" for k in sorted(d)[:3]))
print(f"{sum(runs.values())} pipeline runs and {events} events on {len(conns)} connections: " + ", ".join(f"{k[4:]}={v}" for k, v in sorted(runs.items())))
print(f"{len(changes)} committed change sets with {n} row changes replayed; {short} writes that failed half way and were rolled back; {len(wrong)} wrong")
for w in wrong[:15]: print("  WRONG", w)
sys.exit(bool(wrong))
