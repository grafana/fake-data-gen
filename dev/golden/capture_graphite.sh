#!/bin/sh
# Capture the graphite plaintext output of the ORIGINAL Node app (see docs/development.md for how to get it).
# usage: NODE_APP=/path/to/node-app dev/golden/capture_graphite.sh <graphite-version> <days> <outfile>
# Needs: node, nc (netcat-openbsd). The clock is pinned to 2026-12-23T13:37:21Z and TZ=UTC, which is what
# internal/graphite/golden_test.go expects.
set -eu
: "${NODE_APP:?set NODE_APP to the directory with the Node app (app.js, node_modules)}"
here=$(cd "$(dirname "$0")" && pwd)
v=$1; days=$2; out=$3; port=$((20000 + $$ % 20000))
rm -f "$out.raw"
(timeout 25 nc -l -p "$port" > "$out.raw") &
sleep 1
cd "$NODE_APP"
TZ=UTC timeout 20 node -r "$here/shim.js" app.js --graphite --server 127.0.0.1 --port "$port" \
  --import --days "$days" --graphite-version "$v" > /dev/null 2>&1 || true
sleep 2
wc -lc "$out.raw"
