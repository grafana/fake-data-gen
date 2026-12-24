fake-data-gen
=============

Fake data writer for Grafana datasources. A single static Go binary; the image is built from `Dockerfile` and runs as a non-root
user on `gcr.io/distroless/static`.

The container is configured with environment variables (what `start.sh` used to do):

| Variable | Default | Meaning |
|---|---|---|
| `FD_DATASOURCE` | `graphite` | one of `graphite`, `influxdb`, `influxdb08`, `elasticsearch`, `elasticsearch6`, `elasticsearch7`, `prom`, `opentsdb`, `mysql`, `postgres`, `mssql`, `vertica`, `newrelic`, `grafanaLive` |
| `FD_SERVER` | the container's default gateway (normally the Docker host) | host to write to |
| `FD_PORT` | `2003` | port to write to |
| `FD_GRAPHITE_VERSION` | `0.9` | `1.1` writes tagged series |
| `FD_NR_API_KEY`, `FD_NR_ACCOUNT_ID` | | New Relic credentials (`newrelic` only) |
| `FD_VERBOSE` | | print every event (`newrelic` only) |

Started without arguments the binary behaves like the old script: `--<datasource> --server $FD_SERVER --port $FD_PORT --live --import --days 3 --graphite-version $FD_GRAPHITE_VERSION`.
It also accepts those flags directly (`-g/--graphite`, `-s/--server`, `-p/--port`, `-l/--live`, `-i/--import`, `-d/--days`, `--graphite-version`,
`--influxdb`, `--elasticsearch7`, `--prom`, ...), so `docker run grafana/fake-data-gen --prom` works too.

Some feeds have fixed targets, as they always had: `grafanaLive` and `influxdb08` write to `localhost`, `opentsdb` uses port 4242,
`prom` serves `/metrics` on `:9091`. `--kairosdb` is accepted but exits with an error: it was never implemented in the Node version.

If you want to add a new datasource please use the metrics found in `data/` to produce metrics like the other datasources. This will make it easier for grafana developers to get up to speed faster with your datasource.

The container built by this repo is used by datasource containers in grafana/grafana/docker/blocks

Development
-----------

```sh
go test -race ./...        # unit tests; run with TZ=UTC if you add tests that depend on local time
docker build -t grafana/fake-data-gen .
./start_container.sh       # builds and runs against elasticsearch on the host
```

Layout: `main.go` (flags and job wiring), `internal/<datasource>` (one package per feed), `internal/graphite` (import + live),
`data/` (recorded series, embedded into the binary).

The Go rewrite and its validation against the old Node implementation are described in `GO_REWRITE_PROGRESS.md`.
