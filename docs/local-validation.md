# Running fake-data-gen locally and capturing proof

Status: ideas and plan (2026-12-23), nothing below has been run against your Grafana yet.

## What I found (read-only)

- Your Grafana: `grafana` container, 13.3.1, `localhost:3000`, anonymous access with the **Admin** role (so its HTTP API needs no login).
- It belongs to a different project (`security-vulnerability-obs`): its `provisioning/` directory is bind-mounted from that repo,
  and it sits on that project's docker networks. Adding datasources or dashboards to it changes a running instance of another project.
- `ffmpeg` is installed, and a Chrome profile exists on this machine.

## Option A (recommended): a disposable stack, your Grafana untouched

A `dev/compose.yaml` (project name `fdg-local`, own network, own ports) with:

| Service | Port | Fed by |
|---|---|---|
| grafana (latest, anonymous Admin, provisioned datasources + one dashboard) | 3100 | |
| graphite (`graphiteapp/graphite-statsd`) | 3180 | `fake-data-gen` with `FD_DATASOURCE=graphite` (0.9 and a second one with 1.1) |
| prometheus | 3190 | scrapes `fake-data-gen --prom` on :9091 |
| influxdb 1.8, elasticsearch 7, postgres, mysql | internal | one `fake-data-gen` container each |

- One provisioned dashboard, one row per datasource, each panel showing the series that datasource gets (for graphite: three days
  of history from `--import` plus the live edge; for SQL: `logins.count` by hostname).
- Optional **A/B mode**: also start the last Node image (`git checkout d9784bd~1 && docker build -t fdg-node .`, or the published
  `grafana/fake-data-gen`) writing to a second set of datasources, and put Node and Go panels side by side. Identical shapes
  are the most convincing evidence that the rewrite is faithful.
- Teardown is `docker compose -p fdg-local down -v`; nothing outside that project is touched.

## Option B: use your existing Grafana on :3000

Possible because of anonymous Admin, but it modifies your instance, so I would only do it with your explicit OK:

1. Start only the backends + `fake-data-gen` in the `fdg-local` project, publishing their ports on `127.0.0.1`.
2. Create datasources through `POST /api/datasources` with a recognisable prefix (`fdg-*`) and a dashboard in a folder `fdg-validation`.
   Grafana reaches them through `host.docker.internal` / the host gateway (its own networks cannot see mine).
3. After the recording, delete exactly those objects (`DELETE /api/datasources/uid/...`, folder delete); I would list them first.

## Capturing the video

Ranked by how much of your machine is involved:

1. **Scripted headless browser (best for reproducibility).** Playwright with Chromium and `recordVideo`, driving the Option A
   dashboard: wait for panels to load, scroll row by row, pause 3 s per panel, zoom the time range from "last 3 days" to
   "last 5 minutes" to show the live edge moving. Output is a `.webm`; no access to your Chrome or screen needed.
2. **Claude in Chrome** (the extension, in your real Chrome): I can navigate, scroll and record a GIF of the session. Use this if you
   want it shown in your own Grafana or your own browser profile. Needs you to grant the extension access.
3. **Screen capture with `ffmpeg`** of a window while I drive the browser (`x11grab`, or PipeWire on Wayland). Higher fidelity, but it
   records whatever is on screen, so I would ask you to close private windows first.
4. **Stills instead of video:** Grafana's render API (`/render/d-solo/...`) or panel images every 10 s, stitched with
   `ffmpeg -framerate 2 -i frame_%03d.png`.

## What "good output" means (acceptance checklist for the recording)

- [ ] Graphite: continuous history for 3 days and a live edge that keeps advancing; the 1.1 series appear as tagged series.
- [ ] Prometheus: `counters_logins` / `counters_requests` increasing per label set; `up == 1` for the scrape target.
- [ ] InfluxDB: `logins.count`, `cpu`, `payment.*`, `derivative` (straight line, +100 per tick) and the `logs` annotation events.
- [ ] Elasticsearch: metrics index with a geo point per document, logs index populated.
- [ ] Postgres / MySQL: `grafana_metric` rows arriving, `createdAt` in UTC.
- [ ] A/B: Node and Go panels visually overlay (same shapes; random walks differ in detail, not in range).

## Practical notes

- A 10 s write interval means a useful recording needs about 2 minutes of warm-up for the live part; the import shows immediately.
- Videos stay local by default. If one should be shared, I would put it in a private artifact; any upload to Anthropic gets a
  30-day expiry per the organisation rules.
- Everything is created under the `fdg-local` compose project and `dev/`, nothing under another project's directories.

## Decisions I need from you

1. Option A (disposable stack, my recommendation) or Option B (your Grafana on :3000)?
2. Capture method: scripted headless (1), your Chrome via the extension (2), or screen capture (3)?
3. Should the A/B comparison against the Node image be included?

## Status (2026-12-23)
Option A was implemented in `dev/local/` (see its README): the stack runs, every panel shows live data from the Go image, and
`dev/local/record.cjs` produces the demo video (kept local, git-ignored). No A/B comparison with Node was done, as requested.
