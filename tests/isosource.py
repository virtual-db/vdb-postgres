#!/usr/bin/env python3
"""Test 2: PostgreSQL's isolation tests with their starting rows in a Source.

Before every permutation the spec's setup runs on the Source instead of on
VDB; its schema is copied to VDB without a row and VDB lists the copied
tables as mirrored (resetup.sh). The expected output is PostgreSQL's own.
usage: isosource.py OUTDIR [-n REPEATS] [spec ...]"""
import concurrent.futures as cf, collections, glob, os, re, subprocess, sys, threading, time, pathlib
B, SRC, W = os.environ["PGBIN"], os.environ["PGSRC"], os.environ.get("WORK", "/tmp/s1run")
I = f"{SRC}/src/test/isolation"
SPECS = os.environ.get("SPECS", f"{I}/specs")
KIT = os.path.dirname(os.path.abspath(__file__))
args = sys.argv[1:]
OUT = pathlib.Path(args.pop(0)); (OUT / "out").mkdir(parents=True, exist_ok=True)
N = 1
if args[:1] == ["-n"]: args.pop(0); N = int(args.pop(0))
names = args or [l.split()[1] for l in open(f"{I}/isolation_schedule") if l.startswith("test: ")]
env = dict(os.environ, PGDATESTYLE="Postgres, MDY", PGTZ="PST8PDT", PGISOLATIONTIMEOUT=os.environ.get("LIMIT", "20"), PGOPTIONS="-c lc_messages=C")

def split(text):
    """cut the top-level setup and teardown blocks (before the first session) out"""
    head_end = re.search(r"^session\b", text, re.M).start()
    head, up, down, out, i = text[:head_end], [], [], "", 0
    for m in re.finditer(r"^(setup|teardown)\s*\{", head, re.M):
        if m.start() < i: continue
        depth, j = 1, m.end()
        while depth:
            depth += {"{": 1, "}": -1}.get(head[j], 0); j += 1
        if m[1] == "setup":
            up.append(head[m.end():j - 1]); out += head[i:m.start()] + ("@SETUP@" if len(up) == 1 else ""); i = j
        else:
            down.append(head[m.end():j - 1])
    return up, down, out + head[i:], text[head_end:]

def psql(port, db, *sql, file=None):
    c = [f"{B}/psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-h", W, "-p", str(port), "-U", "postgres", "-d", db]
    for s in sql: c += ["-c", s]
    if file: c += ["-f", file]
    return subprocess.run(c, env=env, capture_output=True, text=True)

one_at_a_time = collections.defaultdict(threading.Lock)   # roles and tablespaces belong to a whole server

def one(t, n):
    text = open(f"{SPECS}/{t}.spec").read()
    if not re.search("CREATE (ROLE|USER|TABLESPACE)", text): return run(t, n)
    with one_at_a_time[t]: return run(t, n)

def run(t, n):
    db = f"src_{t}_{n}".replace("-", "_")
    up, down, head, rest = split(open(f"{SPECS}/{t}.spec").read())
    if not up or "CREATE TABLESPACE" in " ".join(up): return t, "no setup of tables", ""
    for p in (5701, 5702):
        r = psql(p, "postgres", f'DROP DATABASE IF EXISTS "{db}" WITH (FORCE)', f'CREATE DATABASE "{db}"')
        if r.returncode: return t, "cannot", r.stderr
    d = OUT.resolve() / "work"; d.mkdir(exist_ok=True); d.chmod(0o777)
    for x in ("ran", "schema", "log"): (d / f"{db}.{x}").unlink(missing_ok=True)
    (d / f"{db}.up").write_text(";\n".join(up)); (d / f"{db}.down").write_text(";\n".join(down))
    # roles belong to a whole server: made once on both, not in every permutation
    roles = [m[0] for b in up for m in re.finditer(r"CREATE (?:ROLE|USER)\s+(\w+)[^;]*;", b)]
    for q in roles:
        role = q.split()[2].rstrip(";")
        for p in (5701, 5702): psql(p, db, f"DROP ROLE IF EXISTS {role}"); psql(p, db, q)
    up = [re.sub(r"CREATE (?:ROLE|USER)\s+(\w+)[^;]*;", "", b) for b in up]
    head = re.sub(r"DROP (?:ROLE|USER)\s+[^;]*;", "", head)
    # a SELECT in a setup block prints rows, which the expected output has
    def last(b):
        parts = [x.strip() for x in re.sub(r"--.*", "", b).split(";") if x.strip()]
        return parts[-1] + ";" if parts and parts[-1].upper().startswith("SELECT") else ""
    shown = "".join(last(b) for b in up)
    (d / f"{db}.up").write_text(";\n".join(up))
    if "CREATE TABLE" not in " ".join(up).upper(): return t, "no table", ""
    r = psql(5701, "postgres", f'CREATE DATABASE "{db}_x"'); r = psql(5701, db + "_x", *up); psql(5701, "postgres", f'DROP DATABASE "{db}_x"')
    if r.returncode: return t, "cannot", r.stderr
    rest = head.replace("@SETUP@", f"setup {{ COPY (SELECT 1) TO PROGRAM 'KIT={KIT} PGBIN={B} WORK={W} {KIT}/resetup.sh {d} {db}'; {shown} }}\n") + rest
    try:
        r = subprocess.run([f"{I}/isolationtester", f"host={W} port=5702 user=postgres dbname={db}"], input=rest, env=dict(env, PGAPPNAME=f"isolation/{t}"), stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=float(os.environ.get("KILL", "60")))
        out = r.stdout
    except subprocess.TimeoutExpired as e:
        out = (e.stdout or b"").decode() + "\nTIMEOUT\n"
    (OUT / "out" / (f"{t}.out" if n == 0 else f"{t}.{n}.out")).write_text(out)
    for p in (5701, 5702): psql(p, "postgres", f'DROP DATABASE IF EXISTS "{db}" WITH (FORCE)')
    exp = [f"{SPECS}/expected/{t}.out", f"{I}/expected/{t}.out"] + [f"{I}/expected/{t}_{k}.out" for k in range(1, 9)]
    if any(os.path.exists(e) and open(e).read() == out for e in exp): return t, "ok", ""
    # accepted/ holds the reviewed outputs that differ; known.tsv says why each does
    return t, "known" if any(open(a).read() == out for a in glob.glob(f"{KIT}/accepted/{t}.*out")) else "FAIL", ""

start = time.time()
res = {}
with cf.ThreadPoolExecutor(int(os.environ.get("JOBS", "6"))) as ex:
    for t, st, why in ex.map(lambda a: one(*a), [(t, n) for n in range(N) for t in names]):
        res.setdefault(t, []).append((st, why))
with open(OUT / "summary.txt", "w") as f:
    for t in names:
        c = {}
        for st, why in res[t]: c[st] = c.get(st, 0) + 1
        f.write(f"{t}\t" + " ".join(f"{k}={v}" for k, v in c.items()) + "\t" + res[t][0][1].strip().replace("\n", " ")[:160] + "\n")
al = [st for v in res.values() for st, _ in v]
print({k: al.count(k) for k in sorted(set(al))}, f"{time.time()-start:.0f} s")
print("FAIL:", *sorted(t for t in res if any(s == "FAIL" for s, _ in res[t])))
print("not runnable:", *sorted(f"{t}({res[t][0][0]})" for t in res if res[t][0][0] not in ("ok", "FAIL")))
