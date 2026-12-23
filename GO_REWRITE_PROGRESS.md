# Go rewrite: progress log

Working log for the `fmc/go-rewrite` branch. Appended to as the work goes. Times are local (CET), dates YYYY-MM-DD.
The approved plan lives at `~/.claude/plans/let-s-make-a-plan-fluffy-iverson.md`.

## Goal

Replace the Node 22 app with one static Go binary on `gcr.io/distroless/static:nonroot`, keeping the contract
(`grafana/fake-data-gen` image, `FD_*` env vars, CLI flags) so `grafana/grafana` `docker/blocks` keep working.
Node code is **not deleted until every backend is ported**.

## Plan (current)

| Phase | Scope | Status |
|---|---|---|
| Foundation | clock, walk, dataset (embed), jsnum, netdefault | done |
| A | graphite (import + live, 0.9 / 1.1) | done: import is byte-identical to Node (golden), live covered by unit tests |
| A | prometheus, influxdb 1.x, opentsdb, grafanaLive, elasticsearch 2/6/7 | done (unit tests; ES also checked against captured Node requests) |
| A | `main.go` (flags + FD_* env, start.sh equivalent), `go.Dockerfile`, amd64+arm64 build | done, smoke-tested |
| B | mysql / postgres, mssql, newrelic, vertica, influxdb08 | all ported; mysql, postgres, mssql, influxdb 1.x and prometheus verified against real servers; see findings for the rest. kairosdb removed from scope |
| Final | swap Dockerfile, delete Node code, README | done (single commit, easy to revert) |

Validation: golden tests against the Node app (first choice, 40 min budget), property tests as fallback, plain unit
tests for helpers always.
Architectures: CI publishes `linux/amd64,linux/arm64` today and nothing else; the Go image keeps exactly those two.
Dependencies: standard library only in Phase A (Go 1.27).

## Timeline

Times before 10:17 were reconstructed from memory and are approximate (marked `~`); later ones come from `date`.

- 2026-12-23 ~09:55 plan approved; branch `fmc/go-rewrite` cut from `origin/master`.
- 2026-12-23 10:15 commit `a429333`: Go module, `clock`, `walk`, `dataset` + embedded `data/`, `jsnum`, `netdefault`, all with unit tests.
- 2026-12-23 ~10:17 graphite package written (key builder, `FindCurrentIndex`, `Resolution`, import loop, live feed, TCP sink).
- 2026-12-23 ~10:25 graphite unit tests green (`TZ=UTC go test ./...`), commit `a4f113c`.
- 2026-12-23 10:19 golden harness (Node + `node -r` clock/RNG shim, TCP sink) captured `--import --days 1` for graphite 0.9 and 1.1
  (77,160 lines each); Go `Import` matches both **byte for byte** (`internal/graphite/golden_test.go`, goldens gzipped in `testdata/`).
  Golden budget used: ~5 of 40 minutes.
- 2026-12-23 10:22 commits: influx (line protocol + setup + walk + logs), opentsdb, prom (own /metrics exposition), grafanaLive.
- 2026-12-23 10:24 elasticsearch 2/6/7 ported. Captured the real Node requests (stub server + clock shim) for all three versions;
  the Go templates are deep-equal to Node's and the 12 metric documents per tick have identical shapes (`internal/elastic/golden_test.go`).
- 2026-12-23 10:26 `main.go` + `internal/config` (flags identical to Node, FD_* env when run without arguments, default gateway from
  /proc/net/route). `go.Dockerfile` builds on `golang:1.27` and ships on `gcr.io/distroless/static:nonroot`, both pinned by digest.
  **Phase A complete.** Verified: amd64 image 23.6 MB runs as uid 65532 with no shell and wrote 300,075 graphite lines for 3 days
  (import + live); arm64 image cross-compiled without QEMU and checked as `arm64/linux`; Prometheus output has the same shape as the Node client.
  Plan unchanged so far; moving to Phase B.
- 2026-12-23 10:30 SQL feeds (mysql/postgres/mssql) ported onto `database/sql`. The DDL and INSERT are byte-identical to what Sequelize generates
  (captured offline from the Node dependency, golden test). Ran Go and Node side by side against real postgres 17 and mysql 8.4:
  identical table definitions (`\d` / `SHOW CREATE TABLE`) and identical row counts (38 after two ticks).
- 2026-12-23 10:32 newrelic, influxdb08, vertica (extends `sqlfeed`), kairosdb (new) ported; `main.go` no longer rejects any flag.
  Renamed `Dockerfile.go` to `go.Dockerfile` (a `*.go` file breaks `go build ./...`).
- 2026-12-23 10:36 mssql verified against SQL Server 2022: expected schema and 38 rows. (Node's Sequelize/tedious 2.x could not log in to the same server.)
- 2026-12-23 10:35 **swap**: `go.Dockerfile` became `Dockerfile`, `src/` (Node code, package.json, start.sh) removed, `.Dockerignore` renamed to
  `.dockerignore` (Docker ignores the capitalised name), README rewritten. Old Node image 353 MB, final Go image 31.6 MB (23.6 MB before the SQL drivers were linked in).
- 2026-12-23 10:44 **kairosdb removed** (decision by the user): the Node flag called an undefined function, so nothing could depend on it, and the new feed
  could not be run against a real server. `--kairosdb` now exits with a clear error. Real-server checks: influxdb 1.8 and prometheus pass.
- 2026-12-23 10:49 ran opentsdb 2.4.0 and vertica 9.2 for real: opentsdb OK; vertica exposed a **missing driver import** (fixed, with a regression test).
- 2026-12-23 10:51 elasticsearch 7.17.28 run for real: templates and documents accepted. Remaining unverified against real servers: elasticsearch 2 and 6, newrelic.

## Findings and edits to the plan

1. **2026-12-23 ~10:08, Node graphite output is broken today.** `_.template(pattern, {target})` is lodash 3 API. `package.json`
   allows lodash `^4` (locked at 4.18.1), where that call returns a *function*. The shipped image therefore sends the
   function's source code as the metric name (confirmed by running the app against a TCP listener), and `--graphite-version 1.1`
   throws a TypeError on `.replace`. **Decision:** the Go port implements the intended behaviour (substitute the target).
   For golden captures, a scratch copy of the Node app gets the one-line fix `_.template(p)({target})` so the comparison is
   meaningful. This is a deliberate behaviour change to report to the user.
2. **2026-12-23 ~10:20, original loop quirks kept on purpose** (found while writing tests): the import starts with
   `direction = -1`, so the first point is written, the index falls off the front, the loop bounces and writes that
   point again. Ties in `find_current_index` resolve to the later point. Aggregation windows that cross an end re-read the
   boundary point. The `avg` divides by the window size, not the non-null count. The Go tests pin all of these.
3. **2026-12-23 ~10:12, random-walk state is keyed by metric name only** (not name + tags) in every Node writer, so same-named
   series share one value. Kept (`internal/walk`), documented.
4. **2026-12-23 ~10:03, `--kairosdb` has no implementation in Node** (`live_kairosdb` is undefined). Will be written new, last.
5. Tooling: `faketime` is not installed; Node's clock is pinned with a `node -r` shim instead. Node deps are installed in a
   scratch copy outside the repo.
6. 2026-12-23 10:22, **grafanaLive sends null values in Node**: `randomWalk('payments')` is called without start/variation, so the value is
   `undefined + NaN = NaN`, serialised as `null`. Kept byte-compatible (test pins the JSON). Also hard-wired to `http://localhost`.
   Flag for the user: probably a bug worth fixing deliberately later.
7. 2026-12-23 10:22, **opentsdb ignores `--port`** in Node (always 4242). Kept.
8. 2026-12-23 10:24, deliberate robustness changes (failure paths only): influx waits for `/ping` before setup; elasticsearch retries
   connection + template creation every 3 s instead of stopping forever after a failed template PUT; graphite waits for the TCP port
   before importing. Happy paths unchanged.
9. 2026-12-23 10:24, the elasticsearch 6/7 templates use the legacy `"template"` key exactly like Node. Elasticsearch 7+ may reject that in
   favour of `index_patterns`; verified against 7.17.28 on 2026-12-23: accepted (translated to `index_patterns`). ES 8+ would reject it, but the tool only targets 2/6/7.
10. 2026-12-23 10:32, **`Dockerfile.go` was a bad name**: Go compiles every `*.go` file. Renamed to `go.Dockerfile` (`docker build .`).
11. 2026-12-23 10:32, newrelic logged all 54 events per second in Node; the Go version only does so with `FD_VERBOSE=1`.
12. 2026-12-23 10:32, influx 0.8 and grafanaLive always talk to `localhost`, opentsdb always to port 4242, exactly like Node; influx08 also ignores the
    per-series tags (the 0.8 body never used them).
13. 2026-12-23 10:35, `src/events.js` (a stand-alone script that was never wired into `app.js` or the image: it wrote deploy events to a hard-coded
    `localhost:9086` influx) was removed with the rest of `src/`; it remains in git history.
14. 2026-12-23 10:35, the repository had `.Dockerignore`; Docker only reads `.dockerignore`, so the old ignore file never applied.
15. 2026-12-23 10:44, **kairosdb dropped.** `internal/kairos` deleted; the flag stays and errors out ("never worked in the Node version either").
16. 2026-12-23 10:44, testing tip: on this machine `ufw` blocks container-to-host traffic, so a Prometheus container could not scrape
    `host.docker.internal:9091` (the app itself was fine). Run Prometheus with `--network host` and scrape `localhost:9091`.
17. 2026-12-23 10:49, **bug found by the real Vertica run**: `internal/sqlfeed/open.go` lacked the blank import of `vertica-sql-go` (my edit silently did not apply
    after gofmt), so `--vertica` failed with `unknown driver "vertica"`. Unit tests used a recording driver and could not see it. Fixed; added `TestEveryDialectDriverIsRegistered`.

## 2026-12-23 local validation (Option A)
- `dev/local/`: compose stack (Grafana 13.4.1, graphite, prometheus, influxdb 1.8, elasticsearch 7.17, postgres 17 + 6 Go containers),
  provisioned datasources and a 6-panel dashboard, all panels show live data from the Go image.
- `dev/local/record.cjs` records a ~93 s captioned tour (headless Chromium, Playwright); output stays local in `dev/local/out/` (git-ignored).
- Findings: carbon `MAX_CREATES_PER_MINUTE=50` drops the import (fixed in the demo carbon.conf); `--days 3` = 3 passes = about 12 h;
  Playwright fullPage screenshots blank the canvases.
- Still not verified against real servers: elasticsearch 2/6, newrelic.

## 2026-12-23 `--days` bug fixed in the Go import
- Root cause in Node (`src/app.js` `import_metric_data`, last Node commit `d9784bd~1`): the stop condition was `loops >= program.days`, where `loops`
  is incremented each time the index bounces off an end of the recorded series. The recordings cover only ~6 h, so `--days 3` meant 3 passes
  = about 12 h of timestamps; the timestamps (`currentDate`) were never compared with the requested number of days.
- Fix: `graphite.Import` stops when `now - currentDate >= days * 24h`. An all-null aggregation window now also consumes its time slot, which
  keeps such a series terminating (previously only the pass counter ended it).
- The Node stopping rule survives only as the test helper `importPasses` (exported to the golden test via `export_test.go`) so the byte-for-byte
  comparison with Node still holds; new tests: `TestImportReachesBackRequestedDays`, `TestImportAllNullAggregationTerminates`.
- Result: `--days 3` writes ~1.13 M graphite lines spanning 2.9993 days (was 300,075 lines / ~12 h). Dashboard/README text updated.
- Note: a larger one-shot import increases pressure on carbon (see the `MAX_CREATES_PER_MINUTE` finding).
