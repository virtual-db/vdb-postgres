# Known limitations

| Behaviour | Why |
|---|---|
| A change to the Source's schema after start is reported in the log and not applied. Restart VDB to copy it, which discards the Delta | The schema is copied once |
| A Source row updated in VDB stays as VDB left it; later Source changes to it are not seen | The Delta holds the whole row |
| A Source insert of a key the Delta already holds can show as a second row with that key ([vdb-core#36](https://github.com/virtual-db/vdb-core/issues/36)) | Not fixed yet |
| New rows get sequence values above a gap | So that they do not collide with rows the Source adds later |
| A role, grant or password changed on the Source arrives after at most `VDB_GRANT_POLL`; passwords take effect at once | Roles and grants are polled; the Source checks every login |
| A Source superuser is not a superuser in VDB: no server files, programs or library loading. Extensions can only come from the Source | A superuser of VDB's server could leave the container's rules |
| `dblink`, `postgres_fdw` and `file_fdw` are not in the image, and foreign tables, publications and subscriptions are not copied | They reach outside VDB |
| Extensions other than PostgreSQL's own, pgvector and PostGIS are missing, and what depends on them is not copied; the log names each | The image ships a fixed set |
| Triggers of the Source run in VDB | So that writes behave as on the Source |
| Indexes on texts are not used for Source tables when the two servers' collation versions differ, so those queries read more | The two servers would order texts differently |
| Only B-tree indexes read Source rows; other index types read the whole table | |
| `PREPARE TRANSACTION`, replication connections, and moving a cursor backwards through an index are refused | Not supported |
| `session_user` and Source rules about the client's address see VDB's address | VDB passes the login on |
| One event can come before a row's last index entry when an index function catches errors itself | Not fixed yet |
| `CREATE STATISTICS` objects have no statistics until `ANALYZE` | `pg_dump` does not carry them |
