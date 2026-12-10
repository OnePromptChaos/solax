#!/bin/sh
set -eu

DB_PATH="${SOLAX_DB:-/data/server/solax.db}"
TOKEN_FILE="/data/server/client.token"

mkdir -p "$(dirname "$DB_PATH")"

if [ ! -f "$DB_PATH" ]; then
  solax server --db "$DB_PATH" init --name local-cli > "$TOKEN_FILE"
  chmod 0600 "$TOKEN_FILE"
fi

exec solax server --db "$DB_PATH" run --addr 0.0.0.0:8740
