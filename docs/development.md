# Development and testing notes

How the Go rewrite was developed and checked (2026-12-23), so a maintainer can repeat any of it. The chronological log with
decisions is in `GO_REWRITE_PROGRESS.md`; the plan for a Grafana-based demo is in `docs/local-validation.md`.

## Toolchain

| What | Version used | Notes |
|---|---|---|
| Go | 1.27.5 (`go 1.27` in `go.mod`) | `math/rand/v2`, `embed`, no cgo |
| Docker + buildx | 29.10 / buildx 0.39 | |
| Node (only to run the *old* implementation for comparisons) | 26.14 locally (the old image used `node:22-alpine`) | |
| `nc` (netcat-openbsd), `curl`, `python3` | any | used by the capture scripts and smoke tests |

## Unit tests

```sh
go vet ./...
TZ=UTC go test -race -count=1 ./...      # also passes with TZ=America/Los_Angeles
```

No network or Docker is needed. Writers are tested against `httptest` servers, a recording `database/sql` driver, and `net.Listen`.
`internal/graphite/golden_test.go` and `internal/elastic/golden_test.go` compare against files captured from the Node app (below).

## Golden files: how they were produced and how to regenerate

The goldens come from the **last Node version** of this repo (commit `d9784bd~1`), run with:

- the clock pinned to `2026-12-23T13:37:21Z` and `TZ=UTC` (`dev/golden/shim.js`, preloaded with `node -r`; it also seeds `Math.random`),
- one source fix: lodash 4 broke `_.template(pattern, data)` (it returns a function, so the shipped image sent the function source as
  the metric name). In the scratch copy the two call forms were changed to `_.template(pattern)(data)`; the Go code implements that intended behaviour.

```sh
# 1. get the old app into a scratch directory and install its dependencies
export NODE_APP=$(mktemp -d)
git archive d9784bd~1 src | tar -x -C "$NODE_APP" --strip-components=1
(cd "$NODE_APP" && npm install --no-audit --no-fund)
sed -i 's/_.template(meta.pattern, { target: "" })/_.template(meta.pattern)({ target: "" })/; s/_.template(meta.pattern, { target: series.target })/_.template(meta.pattern)({ target: series.target })/' "$NODE_APP/app.js"

# 2. graphite import goldens (gzip into internal/graphite/testdata/import_<v>_days1.txt.gz)
dev/golden/capture_graphite.sh 0.9 1 /tmp/g09 && gzip -9 -n -c /tmp/g09.raw > internal/graphite/testdata/import_0.9_days1.txt.gz
dev/golden/capture_graphite.sh 1.1 1 /tmp/g11 && gzip -9 -n -c /tmp/g11.raw > internal/graphite/testdata/import_1.1_days1.txt.gz

# 3. elasticsearch request goldens (stub server, no Elasticsearch needed)
dev/golden/capture_elastic.sh /tmp/es    # then copy es2/6/7.jsonl to internal/elastic/testdata/node_es{2,6,7}.jsonl

# 4. the SQL Sequelize generated (generated offline, no database needed)
NODE_PATH=$NODE_APP/node_modules node dev/golden/sqlgen_json.js > internal/sqlfeed/testdata/sequelize_sql.json
```

Graphite import output is fully deterministic and must match byte for byte (77,160 lines per version). Live feeds use random walks, so
they are checked structurally (series names, tags, cadence, bounds), not by value.

## Real-server smoke tests

Unit tests cannot prove a datasource accepts the data, so each backend was also run against the real server. Everything below uses
throw-away containers on high host ports; remove them with `docker rm -f <name>`. Build the binary first: `go build -o /tmp/fdg .`

| Backend | Image | Start | Run | Check |
|---|---|---|---|---|
| graphite | none (a TCP listener) | `nc -l -p 24003 > out.txt` | `FD_DATASOURCE=graphite FD_SERVER=127.0.0.1 FD_PORT=24003 /tmp/fdg` | 300,075 lines for `--days 3`; `FD_GRAPHITE_VERSION=1.1` gives tagged names |
| postgres | `postgres:17-alpine` | `docker run -d -p 15432:5432 -e POSTGRES_USER=grafana -e POSTGRES_PASSWORD=password -e POSTGRES_DB=grafana postgres:17-alpine` | `/tmp/fdg --postgres --server 127.0.0.1 --port 15432` | `docker exec <c> psql -U grafana -d grafana -c '\d grafana_metric'` and row count (19 per 10 s tick) |
| mysql | `mysql:8.4` | `docker run -d -p 13306:3306 -e MYSQL_ROOT_PASSWORD=root -e MYSQL_DATABASE=grafana -e MYSQL_USER=grafana -e MYSQL_PASSWORD=password mysql:8.4` (wait ~30 s) | `/tmp/fdg --mysql --server 127.0.0.1 --port 13306` | `mysql -ugrafana -ppassword grafana -e 'SHOW CREATE TABLE grafana_metric\G'` |
| mssql | `mcr.microsoft.com/mssql/server:2022-latest` (about 1.5 GB) | `docker run -d -p 11433:1433 -e ACCEPT_EULA=Y -e 'MSSQL_SA_PASSWORD=Passw0rd!Sa' ...` then, **as separate sqlcmd calls** (`USE` cannot share a batch with `CREATE DATABASE`): `CREATE DATABASE grafana`, `CREATE LOGIN grafana WITH PASSWORD='Password!', CHECK_POLICY=OFF`, and in database `grafana`: `CREATE USER grafana FOR LOGIN grafana; ALTER ROLE db_owner ADD MEMBER grafana;` using `/opt/mssql-tools18/bin/sqlcmd -C -S localhost -U sa -P ...` | `/tmp/fdg --mssql --server 127.0.0.1 --port 11433` | query `sys.columns` for the types, `SELECT COUNT(*)` |
| influxdb 1.x | `influxdb:1.8` | `docker run -d -p 18086:8086 influxdb:1.8` | `/tmp/fdg --influxdb --server 127.0.0.1 --port 18086` | `SHOW RETENTION POLICIES ON site`, `SHOW CONTINUOUS QUERIES`, `SELECT count(value) FROM "logins.count"` |
| prometheus | `prom/prometheus` | scrape config with target `host.docker.internal:9091` (`--add-host host.docker.internal:host-gateway`) | `/tmp/fdg --prom` | target `up == 1` in `/targets`; query `counters_requests` |
| opentsdb | `petergrace/opentsdb-docker` (what the grafana docker block uses) | `docker run -d -p 14242:4242 petergrace/opentsdb-docker` | `/tmp/fdg --opentsdb --server 127.0.0.1` (the port is fixed to 4242 as in Node, so map it to host 4242) | `curl 'localhost:4242/api/query?start=5m-ago&m=sum:logins.count'` |
| vertica | `jbfavre/vertica` (what the grafana docker block uses; user `dbadmin`, database `docker`) | `docker run -d -p 15433:5433 jbfavre/vertica` | `/tmp/fdg --vertica --server 127.0.0.1 --port 15433` | `vsql -c 'select count(*) from grafana_metric'` |
| kairosdb | community image `wangdrew/kairosdb` (no official image; the feed is new, see below) | `docker run -d -p 18080:8080 wangdrew/kairosdb` | `/tmp/fdg --kairosdb --server 127.0.0.1 --port 18080` | `curl -XPOST localhost:18080/api/v1/datapoints/query -d '{"start_relative":{"value":"5","unit":"minutes"},"metrics":[{"name":"logins.count"}]}'` |
| newrelic | none | needs a real account; only unit-tested against an `httptest` server | | |

The old Node app was run against the same postgres, mysql and mssql images (with `node app.js --postgres --server 127.0.0.1 --port ...`
from the scratch copy) to compare table definitions: they were identical for postgres and mysql.
Kairosdb has no Node counterpart: `--kairosdb` called a function that was never written.

## Container image

```sh
docker build -t fake-data-gen .
docker buildx build --platform linux/arm64 -o type=oci,dest=/tmp/arm64.tar .   # cross-compiled, no QEMU; inspect the arch in the OCI config
docker run --rm --network host -e FD_DATASOURCE=graphite -e FD_SERVER=127.0.0.1 -e FD_PORT=2003 fake-data-gen
docker run --rm --entrypoint sh fake-data-gen   # fails on purpose: distroless has no shell
```

Base images (pinned by digest in the `Dockerfile`, 2026-12-23): `golang:1.27` and `gcr.io/distroless/static:nonroot`. Resolve fresh digests with
`docker buildx imagetools inspect <image> --format '{{.Manifest.Digest}}'`.
Sizes measured: old Node image 353 MB; Go image 23.6 MB before the SQL drivers were added, 31.6 MB final.

## Known gaps

See "Things you should know" in the hand-off notes and `GO_REWRITE_PROGRESS.md` (findings 1-14).
