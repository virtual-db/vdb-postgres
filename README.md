# vdb-postgres

VDB for Postgres: a PostgreSQL environment over a read-only Source. Clients connect to VDB with their Source user names and passwords and work as they would on the Source. Every table merges the Source's rows with the environment's own changes, the Delta. The Source is never written, and restarting the container discards the Delta.

This repository assembles VDB for Postgres and publishes its image.

| Part | What it is |
|---|---|
| `main.go`, `keeper.go`, `internal/` | Runs VDB's PostgreSQL, copies the Source's schema and accounts, has the Source check logins, and wires `vdb-core` to the engine |
| [`vdb-postgres-engine`](https://github.com/virtual-db/vdb-postgres-engine) | Reads the Source, stores the Delta through VDB's PostgreSQL, serves the client connection |
| [`vdb-postgres-plugins`](https://github.com/virtual-db/vdb-postgres-plugins) | `vdb.so`, which an unmodified PostgreSQL 18 loads |
| `Dockerfile` | PostgreSQL 18 with its own extensions, pgvector, PostGIS, `vdb.so` and `vdb-postgres` |
| `tests/` | Comparisons with plain PostgreSQL, and `e2e.sh` against the image |

## Run

```sh
docker run -p 5432:5432 \
  -e VDB_SOURCE_HOST=db.example.com -e VDB_SOURCE_USER=vdb_svc -e VDB_SOURCE_PASSWORD=... \
  ghcr.io/virtual-db/vdb-postgres:<version>
```

Then connect to port 5432 with a Source user and password. The port opens when the environment is complete, so a port check is the readiness probe. Create the service account first (`docs/installation.md`). The Source and VDB are PostgreSQL 18.

No release has been published yet; `make image` builds the image.

## Documentation

| Page | Covers |
|---|---|
| `docs/installation.md` | The service account, logins, TLS, running the image |
| `docs/configuration.md` | Every `VDB_*` setting |
| `docs/known-limitations.md` | What VDB does differently from the Source |

## Development

```sh
make lint unit                 # Go only
make image-local e2e           # the image from ../vdb-postgres-plugins and ../vdb-postgres-engine; needs Docker
make build plugin PGBIN=...    # for the comparison tests
make test PGBIN=... PGSRC=...  # about an hour; tests/run.sh says how to run a short one
```

`build/postgres.sh` in `vdb-postgres-plugins` makes the PostgreSQL the tests use and prints `PGBIN` and `PGSRC`.

Until vdb-core and the engine are released, `go.mod` takes them from `../vdb-core` and `../vdb-postgres-engine`. The `Dockerfile` pins a commit of the plugin; `make image-local` uses `../vdb-postgres-plugins` instead.

If the three repositories are private, building from the pinned versions needs a token that can read them: `GIT_AUTH_TOKEN` for `make image`, and the repository secret `VDB_REPOS_TOKEN` for CI and releases.

## Releases

Versions are plain git tags `vX.Y.Z`; a tag starts nothing. Publishing a GitHub release for a tag runs `.github/workflows/release.yml`, which builds the image for `linux/amd64` and `linux/arm64`, runs `tests/e2e.sh` against each, and only then publishes `ghcr.io/virtual-db/vdb-postgres:vX.Y.Z`.

## License

Elastic License 2.0 (`LICENSE.md`). The image also holds PostgreSQL and pgvector (PostgreSQL License) and PostGIS (GPL-2.0-or-later), which keep their own licenses.
