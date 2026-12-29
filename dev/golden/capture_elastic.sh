#!/bin/sh
# Capture the requests the ORIGINAL Node app sends to Elasticsearch 2/6/7 (against a recording stub, no real ES needed).
# usage: NODE_APP=/path/to/node-app dev/golden/capture_elastic.sh <outdir>
# Writes <outdir>/es2.jsonl, es6.jsonl, es7.jsonl (copy to internal/elastic/testdata/node_es*.jsonl).
set -eu
: "${NODE_APP:?set NODE_APP to the directory with the Node app}"
here=$(cd "$(dirname "$0")" && pwd)
out=${1:?output dir}; mkdir -p "$out"
pids=""
for v in "" 6 7; do
  n=${v:-2}; port=$((31000 + n))
  node "$here/stub.js" "$port" "$out/es$n.jsonl" & pids="$pids $!"
  (cd "$NODE_APP" && TZ=UTC timeout 14 node -r "$here/shim.js" app.js --elasticsearch$v --server 127.0.0.1 --port "$port" >/dev/null 2>&1 &)
done
sleep 15
kill $pids 2>/dev/null || true
wc -l "$out"/es*.jsonl
