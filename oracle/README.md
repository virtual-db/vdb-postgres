# The oracle

The same seeded random statements run on VDB and on a plain PostgreSQL 18 holding a full copy of the data, the reference. Every statement's outcome is compared: rows, column names and types, row counts, errors, notices and warnings, the transaction status, and after a write the contents of the tables it changed. At the end of each case the committed contents of every table are compared, the Source's tables must be as they were filled, and the Source's log may hold no write by VDB's account and no password. A release publishes only images that pass.

```sh
VDB_IMAGE=vdb-postgres:dev ./run.sh                      # seeds 1 to 5
VDB_IMAGE=vdb-postgres:dev ./run.sh -seeds-file seeds.txt -steps 300   # as a release
VDB_IMAGE=vdb-postgres:dev ./run.sh -replay regressions/<file>.jsonl
```

Needs Docker and Go. Logs, the report and the minimal case of each mismatch are written to `out/`.

| Mode | What runs |
|---|---|
| `single` | One session: writes, reads, DDL, transactions and savepoints |
| `source` | As `single`, while the Source writes a table and changes its definition |
| `concurrency` | Three sessions at `READ COMMITTED`, `REPEATABLE READ` and `SERIALIZABLE`, interleaved. They never wait for each other |

What is not compared, because VDB differs by design: `ctid` of a Source row, and the values of identity columns.

VDB copies the Source's schema when it starts, so VDB is restarted for every case.

## Use from another program

```go
db, err := oracle.Open(dsn)   // for each of the three
env := oracle.Env{Source: source, VDB: vdb, Reference: reference,
    WaitTables: func(prefix string) error { /* restart VDB, then oracle.WaitReady */ }}
report, err := oracle.Run(env, []int64{1, 2, 3}, 200)   // or RunWith for every mode
```

All three log in as the same role, which may create tables: it owns what the oracle makes. The reference is any PostgreSQL 18 with a database of the same name.
