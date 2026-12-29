# Installation

Run the image `ghcr.io/virtual-db/vdb-postgres:<version>` with the Source settings of `configuration.md`.

## The service account

VDB reads the Source with one account. It reads the data, the schema and the role catalogs, and writes nothing:

```sql
CREATE ROLE vdb_svc LOGIN PASSWORD '...';
GRANT pg_read_all_data TO vdb_svc;
ALTER ROLE vdb_svc BYPASSRLS;   -- only where row-level security policies exist
```

Without `BYPASSRLS` where policies exist, reads fail with an error. They never return a silently short result.

The account needs `CONNECT` on every database VDB should copy, and `VDB_SOURCE_DATABASES` can name them.

## Logins

Clients log in with their Source user name and password, and the Source decides. VDB stores no passwords. It passes the login on to the Source from VDB's own address, so the Source's `pg_hba.conf` rules apply to that address, not the client's.

A rule that lets VDB's address in **without** a password (`trust`) is refused by VDB, because anyone who reaches VDB would get in as that user. `VDB_ALLOW_SOURCE_TRUST=on` accepts it.

## TLS

**To the Source** VDB does what `psql` does by default (`sslmode=prefer`). It uses TLS when the Source offers it and connects unencrypted when it does not, and the certificate is **not checked**. This does not protect against someone who can intercept the connection: they can pose as the Source, or remove TLS and read everything. If the Source asks for the password itself (`password` in `pg_hba.conf`), an unencrypted connection carries it in clear.

To check the certificate, set `VDB_SOURCE_CA_FILE` to the CA that signed it. TLS is then required and the certificate chain is checked against that file, not the host name (`verify-ca`). `VDB_SOURCE_TLS=verify-full` checks the host name too.

**From clients** VDB offers TLS when `VDB_CLIENT_TLS_CERT_FILE` and `VDB_CLIENT_TLS_KEY_FILE` are set, and not otherwise.

With TLS, a driver that binds the login to its connection (`libpq`, JDBC, pg8000) cannot have its login passed on. VDB then asks it for the password inside TLS and logs in to the Source with it; the password is neither stored nor logged. `pgx` (Go) and `postgres.js` do not accept that change in the middle of a login: give them `channel_binding=disable`, or set `VDB_TLS_LOGIN=password` to ask for the password from the start. Without TLS, every driver works.

## Docker Compose

```yaml
services:
  vdb:
    image: ghcr.io/virtual-db/vdb-postgres:<version>
    ports: ["5432:5432"]
    environment:
      VDB_SOURCE_HOST: db.example.com
      VDB_SOURCE_USER: vdb_svc
      VDB_SOURCE_PASSWORD_FILE: /run/secrets/vdb
    secrets: [vdb]
secrets:
  vdb:
    file: ./vdb-password
```

The container runs as user `vdb` (uid 10001). The Delta is stored in `/var/lib/vdb/data`, in the container's own layer unless a volume is mounted there; it is discarded at every start either way. Mount a volume to choose its disk and size.
