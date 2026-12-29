# Configuration

Settings are environment variables. An invalid value stops start-up with a message naming the variable.

| Variable | Default | Meaning |
|---|---|---|
| `VDB_SOURCE_HOST`, `VDB_SOURCE_PORT` | required, 5432 | The Source |
| `VDB_SOURCE_USER`, `VDB_SOURCE_PASSWORD` or `VDB_SOURCE_PASSWORD_FILE` | required, empty | The service account |
| `VDB_SOURCE_DATABASES` | every database the account may connect to | Comma-separated databases to copy |
| `VDB_SOURCE_TLS` | `prefer` | As libpq's `sslmode`: `disable`, `prefer`, `require`, `verify-ca`, `verify-full` (`installation.md`) |
| `VDB_SOURCE_CA_FILE` | empty | PEM file of the CA to check the Source certificate against; empty checks nothing |
| `VDB_LISTEN_PORT` | 5432 | The client port |
| `VDB_CLIENT_TLS_CERT_FILE`, `VDB_CLIENT_TLS_KEY_FILE` | empty | TLS to clients |
| `VDB_TLS_LOGIN` | `relay` | `password` asks a TLS client for its password at once (`installation.md`) |
| `VDB_ALLOW_SOURCE_TRUST` | `off` | `on` accepts logins the Source asks no password for |
| `VDB_SOURCE_TEXT_ORDER` | `check` | `trust` uses indexes on texts although the Source's collation versions differ |
| `VDB_SEQUENCE_GAP` | 1000000 | How far above the Source's position VDB's sequences start, at most a tenth of what is left |
| `VDB_GRANT_POLL`, `VDB_SCHEMA_POLL` | 30s, 60s | How often roles, grants and the schema are compared |
| `VDB_MAX_CONNECTIONS` | 100 | Client sessions of VDB's PostgreSQL |
| `VDB_SHARED_BUFFERS` | `256MB` | Shared buffers of VDB's PostgreSQL |
| `VDB_MEMORY_RESERVE` | 0.10 | Share of memory kept free; writes past it fail |
| `VDB_DELTA_MAX_BYTES` | 0 | A fixed cap on the Delta's size (0: none) |
| `VDB_BATCH_ROWS`, `VDB_BATCH_BYTES` | 4096, 524288 | Rows and bytes per page read from the Source |
| `VDB_INSERT_BATCH` | 1000 | Rows of one statement written together (0: one by one) |
| `VDB_SOURCE_READ_AHEAD` | `on` | Fetch the next page while the last one is used |
| `VDB_SOURCE_SNAPSHOT_IDLE_TIMEOUT`, `VDB_SOURCE_SNAPSHOT_MAX_AGE` | 60s, 15m | Limits of a transaction's view of the Source |
| `VDB_SOURCE_SNAPSHOT_POLICY` | `strict` | `relaxed` renews an expired view instead of failing |
| `VDB_PLUGIN_DIR` | `/var/lib/vdb/plugins` | VDB plugins |
| `VDB_LOG_FORMAT`, `VDB_LOG_LEVEL` | `json`, `info` | `text`; `debug`, `warn`, `error` |
| `VDB_PG_BIN`, `VDB_DATA_DIR`, `VDB_RUN_DIR` | as in the image | Where VDB's PostgreSQL, its data and its sockets are |
