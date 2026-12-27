#!/bin/bash
# The cases of steps/ on VDB for MySQL with the probe plugin, without Docker. ./mysql.sh OUTFILE, as root
#   VDB_MYSQL: the program, built from vdb-mysql
#   MYSQL: an installed mysqld 8.4.13 with vdb.so in its plugin directory
#   INIT: vdb-mysql/image/init-template.sql    USERS: vdb-tests/init/01-users.sql
set -euo pipefail; : "${VDB_MYSQL:?}" "${INIT:?}" "${USERS:?}"; M=${MYSQL:-/usr/local/mysql}
[ -z "${LIMITS:-}" ] || export VDB_DELTA_MAX_BYTES=200000 VDB_SOURCE_SNAPSHOT_IDLE_TIMEOUT=300ms VDB_SOURCE_SNAPSHOT_MAX_AGE=1s # see steps/main.go
mkdir -p "$(dirname "$1")"; O=$(realpath "$1"); cd "$(dirname "$0")"; D=${WORK:-/tmp/plugmy}
AS=(runuser -u vdb --); id vdb >/dev/null
for p in 3306 13307; do (exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null && { echo "port $p is in use" >&2; exit 1; }; done
rm -rf "$D"; mkdir -p "$D"/{certs,ca,plugins/probe}; chmod 777 "$D"
go build -o "$D/plugins/probe/probe" ./probe; go build -o "$D/steps" ./steps; cp "$VDB_MYSQL" "$D/vdb-mysql"
echo '{"name": "probe", "version": "1", "command": ["./probe"]}' >"$D/plugins/probe/manifest.json"
( cd "$D/certs"; exec 2>/dev/null
  openssl req -x509 -newkey rsa:2048 -nodes -keyout ca-key.pem -out ca.pem -days 30 -subj "/CN=vdb-test-ca"
  openssl req -newkey rsa:2048 -nodes -keyout server-key.pem -out server.csr -subj "/CN=source-db"
  printf 'subjectAltName=DNS:localhost,IP:127.0.0.1\n' >ext.cnf
  openssl x509 -req -in server.csr -CA ca.pem -CAkey ca-key.pem -CAcreateserial -out server-cert.pem -days 30 -extfile ext.cnf; chmod 644 ./*.pem; cp ca.pem ../ca/ )
{ echo "CREATE DATABASE testdb;"; grep -v '^--' "$USERS"
  echo "CREATE USER 'refused'@'%' IDENTIFIED WITH caching_sha2_password BY 'testadmin'; GRANT SELECT ON testdb.* TO 'refused'@'%'; USE testdb;"
  cat tables.sql rows.sql; } >"$D/source.sql"; cp "$INIT" "$D/template.sql"; chmod 644 "$D"/*.sql
"${AS[@]}" "$M/bin/mysqld" --no-defaults --initialize-insecure --datadir="$D/source" --init-file="$D/source.sql" --log-error="$D/source.err" & a=$!
"${AS[@]}" "$M/bin/mysqld" --no-defaults --initialize-insecure --datadir="$D/template" --plugin-dir="$M/lib/plugin" --plugin-load-add=auth_socket.so \
  --init-file="$D/template.sql" --innodb-redo-log-capacity=8M --log-error="$D/template.err" & b=$!; wait $a; wait $b
"${AS[@]}" mkdir -p "$D"/vdb/{mysql,tmp,files,run}
"${AS[@]}" "$M/bin/mysqld" --no-defaults --datadir="$D/source" --port=13307 --socket="$D/source.sock" --loose-mysqlx=OFF \
  --ssl-ca="$D/certs/ca.pem" --ssl-cert="$D/certs/server-cert.pem" --ssl-key="$D/certs/server-key.pem" >>"$D/source.err" 2>&1 & S=$!
V=; trap '[ -z "$V" ] || kill $V; wait $V 2>/dev/null || true; kill $S; wait $S 2>/dev/null || true' EXIT
up() { for _ in $(seq 240); do (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null && return 0; sleep 0.5; done; echo "nothing on port $1" >&2; return 1; }
up 13307
"${AS[@]}" env PATH="$PATH:$M/bin" VDB_SOURCE_HOST=127.0.0.1 VDB_SOURCE_PORT=13307 VDB_SOURCE_USER=vdb_svc VDB_SOURCE_PASSWORD=vdbsvc VDB_SOURCE_DATABASES=testdb \
  VDB_LOG_FORMAT=text VDB_CA_DIR="$D/ca" VDB_MYSQLD_TEMPLATE="$D/template" VDB_MYSQLD_DATADIR="$D/vdb/mysql" VDB_MYSQLD_TMPDIR="$D/vdb/tmp" \
  VDB_MYSQLD_FILES_DIR="$D/vdb/files" VDB_PLUGIN_DIR="$D/plugins" VDB_RUN_DIR="$D/vdb/run" PROBE_LOG="$D/probe.log" PROBE_TRANSFORMS=testdb.t.v \
  "$D/vdb-mysql" >"$D/vdb.log" 2>&1 & V=$!
up 3306 || { tail -20 "$D/vdb.log" >&2; exit 1; }
"$D/steps" mysql "USER:testadmin@tcp(127.0.0.1:3306)/testdb?tls=skip-verify" "$D/probe.log" "root@unix($D/source.sock)/testdb" >"$O"
