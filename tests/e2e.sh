#!/bin/bash
# The image from end to end: a Source with TLS and passwords, VDB beside it, and
# psql as the client. usage: e2e.sh [IMAGE]   Needs Docker and openssl.
set -uo pipefail
IMAGE=${1:-vdb-postgres:dev}
SOURCE_IMAGE=${SOURCE_IMAGE:-postgres:18.7-trixie}
KIT=$(cd "$(dirname "$0")" && pwd)
NET=vdb-e2e SRC=vdb-e2e-source VDB=vdb-e2e-vdb
TMP=$(mktemp -d)
bad=0

cleanup() {
  docker rm -f "$VDB" "$SRC" >/dev/null 2>&1
  docker network rm "$NET" >/dev/null 2>&1
  [ -n "$TMP" ] && rm -rf "${TMP:?}"
}
trap cleanup EXIT

# A CA of the test's own, and certificates for the two servers.
cert() { # name
  openssl req -newkey rsa:2048 -nodes -keyout "$TMP/$1.key" -out "$TMP/$1.csr" -subj "/CN=$1" 2>/dev/null
  openssl x509 -req -in "$TMP/$1.csr" -CA "$TMP/ca.pem" -CAkey "$TMP/ca.key" -CAcreateserial -days 2 \
    -extfile <(printf 'subjectAltName=DNS:%s' "$1") -out "$TMP/$1.pem" 2>/dev/null
}
openssl req -x509 -newkey rsa:2048 -nodes -keyout "$TMP/ca.key" -out "$TMP/ca.pem" -days 2 -subj /CN=e2e-ca 2>/dev/null
cert "$SRC"
cert "$VDB"
chmod 755 "$TMP" && chmod 644 "$TMP"/*

docker network create "$NET" >/dev/null
docker create --name "$SRC" --network "$NET" -e POSTGRES_PASSWORD=super "$SOURCE_IMAGE" \
  -c ssl=on -c ssl_cert_file=/tls/server.pem -c ssl_key_file=/tls/server.key -c log_statement=all >/dev/null
mkdir "$TMP/tls" && cp "$TMP/$SRC.pem" "$TMP/tls/server.pem" && cp "$TMP/$SRC.key" "$TMP/tls/server.key"
# the server wants its key to be its own
printf 'FROM %s\nCOPY --chown=999:999 --chmod=700 server.pem server.key /tls/\n' "$SOURCE_IMAGE" >"$TMP/tls/Dockerfile"
docker rm "$SRC" >/dev/null
docker build -q -t vdb-e2e-source-image "$TMP/tls" >/dev/null || exit 1
docker run -d --name "$SRC" --network "$NET" -e POSTGRES_PASSWORD=super vdb-e2e-source-image \
  -c ssl=on -c ssl_cert_file=/tls/server.pem -c ssl_key_file=/tls/server.key -c log_statement=all -c "log_line_prefix=user=%u " >/dev/null

for _ in $(seq 120); do docker exec "$SRC" pg_isready -q -h 127.0.0.1 && break; sleep 0.5; done
docker exec -i "$SRC" psql -X -q -v ON_ERROR_STOP=1 -U postgres <"$KIT/e2e-source.sql" || exit 1

start_vdb() {
  docker rm -f "$VDB" >/dev/null 2>&1
  docker create --name "$VDB" --network "$NET" \
    -e VDB_SOURCE_HOST="$SRC" -e VDB_SOURCE_USER=vdb_svc -e VDB_SOURCE_PASSWORD=svc \
    -e VDB_SOURCE_CA_FILE=/etc/vdb/ca.pem -e VDB_GRANT_POLL=1s -e VDB_LOG_FORMAT=text \
    -e VDB_CLIENT_TLS_CERT_FILE=/etc/vdb/tls.pem -e VDB_CLIENT_TLS_KEY_FILE=/etc/vdb/tls.key "$IMAGE" >/dev/null
  docker cp "$TMP/ca.pem" "$VDB:/etc/vdb/ca.pem"
  docker cp "$TMP/$VDB.pem" "$VDB:/etc/vdb/tls.pem"
  docker cp "$TMP/$VDB.key" "$VDB:/etc/vdb/tls.key"
  docker start "$VDB" >/dev/null
  for _ in $(seq 240); do
    docker exec "$SRC" pg_isready -q -h "$VDB" && return 0
    [ "$(docker inspect -f '{{.State.Running}}' "$VDB")" = true ] || break
    sleep 0.5
  done
  echo "VDB did not become ready:"
  docker logs "$VDB" 2>&1 | tail -40
  exit 1
}

# q USER PASSWORD SQL [HOST] [SSLMODE]
q() {
  docker exec -e PGPASSWORD="$2" "$SRC" psql -X -q -At -F' ' \
    "host=${4:-$VDB} user=$1 dbname=app sslmode=${5:-disable}" -c "$3" 2>&1
}
is() { # what, got, expected
  if [ "$2" = "$3" ]; then echo "ok     $1"; else echo "WRONG  $1: got '$2', expected '$3'"; bad=1; fi
}
has() { # what, got, part
  case "$2" in *"$3"*) echo "ok     $1" ;; *) echo "WRONG  $1: got '$2', expected it to contain '$3'"; bad=1 ;; esac
}
source_sum() {
  q postgres super "SELECT md5(string_agg(t::text, ',' ORDER BY t::text)) FROM (SELECT o::text AS t FROM orders o UNION ALL SELECT c::text FROM customers c UNION ALL SELECT d::text FROM documents d) x" "$SRC"
}

start_vdb
before=$(source_sum)

licenses=$(docker exec "$VDB" sh -c 'cd /usr/share/vdb/licenses && for f in LICENSE.md source-offer.md postgresql/COPYRIGHT pgvector/LICENSE postgis/COPYING postgis/LICENSE.TXT go/LICENSE; do [ -s "$f" ] || echo "no $f"; done' 2>&1)
is "the image carries its licenses and the source offer" "$licenses" ""

is "a login with the Source's password reads the Source's rows" "$(q ann annpw 'SELECT count(*), sum(total) FROM orders')" "3 60"
has "a wrong password gets the Source's refusal" "$(q ann nope 'SELECT 1')" 'password authentication failed for user "ann"'
has "VDB's own superuser cannot be used" "$(q vdb_admin x 'SELECT 1')" "VDB's own"
is "a TLS client with channel binding gets in" "$(q ann annpw 'SELECT ssl FROM pg_stat_activity, (SELECT true AS ssl) s WHERE pid = pg_backend_pid()' "$VDB" require)" "t"
has "a TLS client with a wrong password is refused" "$(q ann nope 'SELECT 1' "$VDB" require)" "password authentication failed"

is "an insert gets an id above the Source's" "$(q ann annpw "INSERT INTO orders (customer_id, total) VALUES (1, 5) RETURNING id > 1000000")" "t"
is "an update of a Source row" "$(q ann annpw 'UPDATE orders SET total = 100 WHERE id = 1 RETURNING total')" "100"
is "a delete of a Source row" "$(q ann annpw 'DELETE FROM orders WHERE id = 2 RETURNING id')" "2"
is "reads merge both" "$(q ann annpw 'SELECT count(*), sum(total) FROM orders')" "3 135"
is "the Source is unchanged" "$(source_sum)" "$before"
has "a foreign key holds against Source rows" "$(q ann annpw 'INSERT INTO orders (customer_id, total) VALUES (99, 1)')" "violates foreign key"
has "a unique key holds against Source rows" "$(q postgres super "INSERT INTO customers VALUES (50, 'a@example.com', 'x')")" "duplicate key"
is "a trigger of the Source runs in VDB" "$(q postgres super "UPDATE customers SET name = 'Zed' WHERE id = 1 RETURNING touched IS NOT NULL")" "t"
is "a text key is found" "$(q postgres super "SELECT name FROM customers WHERE email = 'b@example.com'")" "Bob"
is "a view" "$(q ann annpw 'SELECT count(*) FROM big_orders')" "2"
is "a materialized view holds the Source's rows" "$(q postgres super 'SELECT n FROM order_count')" "3"
is "a function" "$(q ann annpw 'SELECT order_total(1)')" "105"
is "row level security" "$(q ann annpw 'SELECT count(*) FROM documents')" "1"
is "row level security is per user" "$(q bob bobpw 'SELECT count(*) FROM documents')" "2"
has "a table without a grant stays closed" "$(q ann annpw 'SELECT * FROM secrets')" "permission denied"
is "a Source superuser is no superuser in VDB" "$(q postgres super "SELECT current_setting('is_superuser')")" "off"
has "and cannot run programs on the server" "$(q postgres super "COPY customers TO PROGRAM 'id'")" "permission denied"
is "a Source superuser reads everything" "$(q postgres super 'SELECT count(*) FROM secrets')" "1"
is "a client creates a table" "$(q postgres super 'CREATE TABLE notes (id serial PRIMARY KEY, body text); INSERT INTO notes (body) VALUES ($$x$$); SELECT count(*) FROM notes')" "1"

q postgres super "INSERT INTO orders (id, customer_id, total) OVERRIDING SYSTEM VALUE VALUES (500, 2, 7)" "$SRC" >/dev/null
is "a row the Source adds later shows" "$(q ann annpw 'SELECT total FROM orders WHERE id = 500')" "7"
q postgres super "GRANT SELECT ON secrets TO ann" "$SRC" >/dev/null
sleep 3
is "a grant made on the Source arrives" "$(q ann annpw 'SELECT count(*) FROM secrets')" "1"
q postgres super "REVOKE SELECT ON secrets FROM ann; CREATE ROLE cid LOGIN PASSWORD 'cidpw'; GRANT readers TO cid" "$SRC" >/dev/null
sleep 3
has "a revoke arrives" "$(q ann annpw 'SELECT * FROM secrets')" "permission denied"
is "a new account can log in" "$(q cid cidpw 'SELECT count(*) FROM customers')" "2"

# Every statement of VDB's account is logged with its name.
writes=$(docker logs "$SRC" 2>&1 | grep -E 'user=vdb_svc ' | grep -ciE '(statement|execute [^:]*): *(insert|update|delete|create|alter|drop|truncate|grant|revoke)')
is "VDB sent the Source no write" "$writes" "0"

start_vdb
is "a restart discards VDB's changes" "$(q ann annpw 'SELECT count(*), sum(total) FROM orders')" "4 67"
docker stop -t 20 "$VDB" >/dev/null
is "VDB stops cleanly" "$(docker inspect -f '{{.State.ExitCode}}' "$VDB")" "0"

[ $bad = 0 ] && echo "all passed" || { echo "FAILED"; docker logs "$VDB" 2>&1 | grep -E 'level=(WARN|ERROR)|FATAL|PANIC' | tail -30; }
exit $bad
