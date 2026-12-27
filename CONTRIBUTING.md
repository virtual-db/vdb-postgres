# Contributing to vdb-postgres

> [!IMPORTANT]
> ### Public Contributions Are Not Yet Open
>
> VirtualDB is not currently accepting public pull requests. Please open an issue instead.

## What belongs here

The assembly of VDB for Postgres: running its PostgreSQL, the schema and account copy, logins, settings, the image and its releases, and the tests. Storage and Source reads belong in `vdb-postgres-engine`, anything any database could use in `vdb-core`, and C in `vdb-postgres-plugins`.

## Rules

- The Source is never written.
- The merge of Source and Delta is decided in Go, never in PostgreSQL or C.
- Never log a password or a row value.
- `make lint unit` is clean, and `make image-local e2e` passes.
