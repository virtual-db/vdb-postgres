#!/usr/bin/env python3
"""Turns speed.sh's raw.csv into tables: the median of the runs. usage: speed-summary.py raw.csv"""
import csv, collections, statistics as st, sys

ms, about, kinds = collections.defaultdict(list), {}, collections.defaultdict(lambda: collections.defaultdict(list))
for r in csv.DictReader(open(sys.argv[1])):
    k = r["test"], int(r["source_rows"]), int(r["changed_rows"]), r["system"]
    ms[k].append(float(r["ms"])); about[k] = int(r["rows_concerned"])
    for f in r["vdb_messages (kind=number/ms)"].split():
        name, v = f.split("="); n, t = v.split("/"); kinds[k][name].append((int(n), float(t)))
READS = ["scan", "range", "join", "lookup"]
def kind(k, names, i): return sum(st.median(x[i] for x in kinds[k][n]) for n in kinds[k] if n in names or names == "steps" and n.startswith("step_"))
def num(x): return f"{x:,.0f}" if x >= 100 else f"{x:.1f}" if x >= 10 else f"{x:.2f}"

print("## Reads\n\nTimes per row the test is about, in µs. `question` is the time from sending the list of Source rows to having PostgreSQL's answer. `Source` is the time of the queries on the Source.\n")
print("| Test | Source rows | Changed rows | Plain | VDB | of that: Source | question | Questions | Questions, µs each |\n|---|--:|--:|--:|--:|--:|--:|--:|--:|")
for t in READS:
    for k in sorted(k for k in ms if k[0] == t and k[3] == "vdb"):
        n, p = about[k], k[:3] + ("plain",)
        q, qt = kind(k, ["step_h"], 0), kind(k, ["step_h"], 1)
        print(f"| {t} | {k[1]:,} | {k[2]:,} | {num(st.median(ms[p]) * 1000 / n)} | {num(st.median(ms[k]) * 1000 / n)} | {num(kind(k, ['source'], 1) * 1000 / n)} | {num(qt * 1000 / n)} | {q:,.0f} | {num(qt * 1000 / q) if q else '-'} |")
print("\n## Writes\n\nPer changed row. `Messages` counts each message with its answer: `requests` are PostgreSQL asking Go, `steps` are Go asking PostgreSQL.\n")
print("| Statement | Source rows | Rows changed | Plain, ms | VDB, ms | Times slower | VDB, µs per row | Requests per row | Steps per row | Source queries per row | µs in steps | µs in Source queries |\n|---|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|")
for t in dict.fromkeys(k[0] for k in ms if k[0] not in READS):
    for k in sorted(k for k in ms if k[0] == t and k[3] == "vdb"):
        n, a, b = about[k], st.median(ms[k[:3] + ("plain",)]), st.median(ms[k])
        print(f"| {t} | {k[1]:,} | {n:,} | {num(a)} | {num(b)} | {num(b / a)} | {num(b * 1000 / n)} | {kind(k, ['requests'], 0) / n:.1f} | {kind(k, 'steps', 0) / n:.1f} | {kind(k, ['source'], 0) / n:.1f} | {num(kind(k, 'steps', 1) * 1000 / n)} | {num(kind(k, ['source'], 1) * 1000 / n)} |")
print("\n## One step\n\nThe time of one message to PostgreSQL and its answer, over all statements that change rows.\n\n| Step | Number | µs each |\n|---|--:|--:|")
WHAT = dict(h="which of these Source rows are hidden (a batch)", l="lock a Source row's identity", f="find the newest change of a Source row", u="store a new version", d="remove a row", i="store a new row", n="unlock an identity", s="lock a stored row")
tot = collections.defaultdict(lambda: [0, 0.0])
for k in kinds:
    if k[0] in READS: continue
    for name, v in kinds[k].items():
        if name.startswith("step_"): tot[name[5:]][0] += sum(x[0] for x in v); tot[name[5:]][1] += sum(x[1] for x in v)
for c, (n, t) in sorted(tot.items(), key=lambda x: -x[1][0]): print(f"| {WHAT.get(c, c)} | {n:,} | {num(t * 1000 / n)} |")
print("\n## Spread\n\nLargest and smallest run, over the median, for each measurement on VDB; the ten widest.\n\n| Test | Source rows | Changed rows | Smallest | Median | Largest, ms |\n|---|--:|--:|--:|--:|--:|")
for k in sorted((k for k in ms if k[3] == "vdb"), key=lambda k: (min(ms[k]) - max(ms[k])) / st.median(ms[k]))[:10]:
    print(f"| {k[0]} | {k[1]:,} | {k[2]:,} | {num(min(ms[k]))} | {num(st.median(ms[k]))} | {num(max(ms[k]))} |")
