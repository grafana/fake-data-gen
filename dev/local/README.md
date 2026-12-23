# Local demo stack (disposable)

Runs the Go image against real backends and reads the data back through Grafana. Nothing here is used by the image build.

```sh
docker compose -f dev/local/compose.yaml up -d --build     # first start pulls ~2 GB
# Grafana (anonymous Admin, local only): http://localhost:3100/d/fake-data-gen
# wait ~1 min: elasticsearch is slow to start, graphite history is imported in a few seconds
docker compose -f dev/local/compose.yaml down -v           # tear down, drops all data
```

Ports (all bound to 127.0.0.1 except where noted): Grafana 3100, Graphite 3180, Prometheus 3190.

## Record the tour as a video

Headless Chromium + Playwright (nothing touches your own browser); output is git-ignored.

```sh
mkdir -p /tmp/pw && cd /tmp/pw && PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1 npm i playwright && npx playwright install ffmpeg
cd - && NODE_PATH=/tmp/pw/node_modules node dev/local/record.cjs     # -> dev/local/out/fake-data-gen-demo.{webm,mp4}
```

## Traps found while building this

- The stock graphite-statsd image has carbon `MAX_CREATES_PER_MINUTE = 50`, which silently drops most of the one-shot
  `--import`. `graphite/carbon.conf` sets it to `inf`.
- The Node version treated `--days N` as N passes over the 6 h recording (so `--days 3` gave about 12 h). The Go import fixes this and
  writes N real days; with the demo's `10s:1d,1m:7d` retention that is about 1.1 M lines per graphite container.
- Playwright `fullPage` screenshots render Grafana canvases blank; use a viewport screenshot.
- Grafana is pinned to 13.4.1 so the provisioned dashboard stays valid.
