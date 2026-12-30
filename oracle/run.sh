#!/bin/sh
# Starts the oracle's environment with $VDB_IMAGE, runs the oracle from the host
# with the given flags, saves the logs to out/, and tears the environment down.
# The exit code is the oracle's. usage: VDB_IMAGE=... ./run.sh [flags]
set -e
cd "$(dirname "$0")"
: "${VDB_IMAGE:=vdb-postgres:dev}"
export VDB_IMAGE
dc="docker compose -f $PWD/compose.yml"
$dc down -v >/dev/null 2>&1 || true
rm -rf out && mkdir -p out
trap '$dc logs --no-color >out/compose.log 2>&1; $dc down -v >/dev/null 2>&1' EXIT
# VDB last: it copies the Source once the Source is there.
$dc up -d --wait source-db reference
$dc up -d vdb
go run ./cmd/oracle -out out -restart "$dc restart -t 10 vdb" -source-log "$dc logs --no-log-prefix --no-color source-db" "$@"
