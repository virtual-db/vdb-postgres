#!/usr/bin/env python3
"""Compares what the client saw and the plugin was told on VDB for MySQL and on VDB for Postgres.
usage: compare.py MYSQL.txt POSTGRES.txt [-v]     -v: print the calls of every case, not only of those that differ

Not compared: ids, times, bytes that encode a key (each engine has its own), requests to the Source (each
engine asks in its own way), what happens while the servers start, and the order of events, which vdb-core
delivers in the background. Also not how many rows come in one call: rows of the same table that come one after the other in
vdb.records.merged, vdb.write.insert, vdb.write.delete and their events are put together.
Calls of the points of a pipeline are one line when they carry the same payload."""
import collections, json, re, sys

def short(at, p):
    """The parts of a payload that must agree."""
    g = lambda k: p.get(k)
    table = (g("Table") or "").split(".")[-1]
    row = lambda r: "(" + ", ".join("NULL" if v is None else str(v) for v in r) + ")"
    old = lambda r: "" if not r else {0: "Source row", 1: "VDB row"}.get(int(r.get("Origin") or 0), "?")
    name = at.removeprefix("event ")
    if name.startswith("vdb.connection"): return g("User")
    if name.startswith("vdb.query.received"): return g("Query")
    if name == "vdb.query.completed": return f'{g("Query")} | changed {g("RowsAffected")}, sent {g("RowsSent")}, {"failed" if g("ErrorCode") else "ok"}'
    if name.startswith(("vdb.transaction.begin", "vdb.transaction.started")): return "read only" if g("ReadOnly") else ""
    if name.startswith("vdb.transaction.commit"):
        c = g("Change") or {}
        n = lambda k: len(c.get(k) or [])
        return f'{n("Rows")} rows, {n("Touched")} Source rows hidden, {n("Truncate")} tables emptied' + (f', {n("Catalog")} tables changed' if n("Catalog") else "")
    if name.startswith("vdb.transaction.rol"): return "to a savepoint" if g("Savepoint") else ""
    if name.startswith("vdb.records"): return f'{table} [{", ".join(g("Columns") or [])}] ' + " ".join(map(row, g("Rows") or []))
    if name.startswith(("vdb.write.insert", "vdb.record.inserted")): return f'{table} ' + " ".join(map(row, g("Rows") or []))
    if name.startswith(("vdb.write.update", "vdb.record.updated")): return f'{table} {old(g("Old"))} to {row(g("New") or [])}'
    if name.startswith(("vdb.write.delete", "vdb.record.deleted")): return f'{table} {old(g("Old"))}'
    if name.startswith(("vdb.write.truncate", "vdb.table.truncated")): return f'{table} {"DELETE" if g("Delete") else "TRUNCATE"}'
    if name.startswith("vdb.schema"): return f'{table} {g("Kind")} {g("Columns")}'
    if name == "vdb.source.requested": return f'{g("Table") or g("table_name")}, {g("Rows") if "Rows" in p else g("rows")} rows'
    if name == "vdb.limit.reached": return f'{g("Limit")}'
    if name == "vdb.key.conflict": return table
    return ""

JOIN = {"vdb.records.merged", "vdb.write.insert", "vdb.write.delete"}
def tidy(rows):
    """The rows in one order, with the names of the columns once."""
    head = re.findall(r"\[.*?\]", rows)[:1]
    return " ".join(head + sorted(re.findall(r"\(.*?\)|Source row|VDB row", rows)))

def load(path):
    cases, cur = {}, None
    for l in open(path):
        l = re.sub("x{99,}", "xx", l.rstrip("\n"))
        if l.startswith("## "): cur = cases[l[3:]] = {"client": [], "calls": [], "events": collections.Counter(), "asked": 0}
        elif l.startswith("client "): cur["client"].append(l[7:])
        else:
            d = json.loads(l[7:]); at, s = d["at"], short(d["at"], d["payload"] or {})
            if at == "event vdb.source.requested": cur["asked"] += 1
            elif at.startswith("event vdb.record.") and "Rows" in d["payload"]:
                for r in d["payload"]["Rows"]: cur["events"][at[6:] + "  " + short(at, d["payload"] | {"Rows": [r]})] += 1
            elif at.startswith("event "): cur["events"][at[6:] + "  " + s] += 1
            else: cur["calls"].append((at, s))
    for c in cases.values():
        out = []
        # VDB for MySQL reports logins in the background, so their calls mix with those of the first statement.
        c["calls"].sort(key=lambda x: 0 if x[0].startswith("vdb.connection.opened") else 1)
        for at, s in c["calls"]:
            pipe, pt = at.rsplit(".", 1)
            if out and pt != "build_context" and out[-1][0] == pipe and out[-1][2] == s: out[-1][1].append(pt)
            else: out.append([pipe, [pt], s])
        joined = []
        for pipe, pts, s in out:
            t, _, rows = s.partition(" ")
            whole = pts[0] == "build_context" and pts[-1] == "emit"
            if joined and whole and pipe in JOIN and joined[-1][0] == pipe and joined[-1][3] and joined[-1][2].partition(" ")[0] == t:
                joined[-1][2] = f"{t} " + tidy(joined[-1][2].partition(" ")[2] + " " + rows)
            else: joined.append([pipe, pts, s if pipe not in JOIN or not whole else f"{t} {tidy(rows)}", whole])
        out = [x[:3] for x in joined]
        full = lambda p, pts: p + ("" if pts[-1] == "emit" and pts[0] == "build_context" else " <" + ", ".join(pts) + ">")
        c["calls"] = [full(p, pts) + "  " + s for p, pts, s in out]
        # An error's text is each server's own.
        c["client"] = [re.sub(r"=>  ERROR.*?((?:driverapi|probe|VDB|no entry|not allowed|no begin|no commit).*)?$", "=>  ERROR", x) for x in c["client"]]
        c["client"] = [re.sub(r"ON DUPLICATE KEY UPDATE.*?=>|ON CONFLICT.*?=>|INSERT IGNORE", "...", x) for x in c["client"]]
    cases["server start"]["calls"] = [x for x in cases["server start"]["calls"] if x.startswith("vdb.server")]
    cases["server start"]["events"] = collections.Counter()
    return cases

a, b = load(sys.argv[1]), load(sys.argv[2]); same = 0
for name in a:
    x, y = a[name], b.get(name, {"client": ["missing"], "calls": [], "events": {}})
    diff = [k for k in ("client", "calls", "events") if x[k] != y[k]]
    if not diff: same += 1
    if not diff and "-v" not in sys.argv: continue
    print(f"\n## {name}" + (f": different {' and '.join(diff)}" if diff else ": the same"))
    for k in ("client", "calls"):
        if x[k] == y[k]: print("\n".join(f"  both      {l}" for l in x[k]) if "-v" in sys.argv or k == "client" else f"  both      {len(x[k])} {k}"); continue
        for side, z in (("MySQL", x), ("Postgres", y)): print("\n".join(f"  {side:9} {l}" for l in z[k]) or f"  {side:9} none")
    for e in sorted(set(x["events"]) | set(y["events"])):
        n, m = x["events"].get(e, 0), y["events"].get(e, 0)
        if n != m: print(f"  event     MySQL {n}, Postgres {m}: {e}")
print(f"\nrequests to the Source reported: MySQL {sum(x['asked'] for x in a.values())}, Postgres {sum(x['asked'] for x in b.values())}")
print(f"{same} of {len(a)} cases are the same")
