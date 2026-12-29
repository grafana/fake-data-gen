// Records a scripted tour of the demo dashboard as a video (headless Chromium, nothing from your own browser or screen).
//
//   npm install --prefix /tmp/pw playwright            # with PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1: the system Chromium is used
//   NODE_PATH=/tmp/pw/node_modules node dev/local/record.cjs [out-dir]
//
// Env: GRAFANA_URL (default http://localhost:3100), CHROMIUM (default /usr/bin/chromium).
// Output: <out-dir>/fake-data-gen-demo.webm and, when ffmpeg is installed, .mp4 (default out-dir: dev/local/out).
const { chromium } = require('playwright');
const { execFileSync } = require('child_process');
const fs = require('fs');
const path = require('path');

const base = process.env.GRAFANA_URL || 'http://localhost:3100';
const outDir = path.resolve(process.argv[2] || path.join(__dirname, 'out'));
const W = 1600, H = 1300;

const tour = [
  { url: '?kiosk', hold: 9, text: 'fake-data-gen (Go image) writing to 5 real backends, read back through Grafana' },
  { url: '?kiosk&viewPanel=1', hold: 7, text: 'Graphite: --import (about 12 h of history) + --live, then the live edge keeps moving' },
  { url: '?kiosk&viewPanel=2', hold: 6, text: 'Graphite 1.1: tagged series (name;dc=..;app=..;server=..)' },
  { url: '?kiosk&viewPanel=3&from=now-5m&to=now', hold: 6, text: 'Prometheus: /metrics served by the Go binary, scraped every 5 s by a real Prometheus' },
  { url: '?kiosk&viewPanel=4&from=now-5m&to=now', hold: 6, text: 'InfluxDB 1.8: line protocol over HTTP (databases, retention policies, continuous queries created on start)' },
  { url: '?kiosk&viewPanel=5&from=now-5m&to=now', hold: 6, text: 'Elasticsearch 7.17: index templates + one document per series every 10 s' },
  { url: '?kiosk&viewPanel=6&from=now-5m&to=now', hold: 6, text: 'PostgreSQL 17: rows inserted into grafana_metric (UTC timestamps)' },
  { url: '?kiosk&from=now-5m&to=now', hold: 12, text: 'All backends, last 5 minutes, auto-refreshing every 5 s' },
];

async function caption(page, text) {
  await page.evaluate((t) => {
    let el = document.getElementById('fdg-caption');
    if (!el) {
      el = document.createElement('div');
      el.id = 'fdg-caption';
      el.style.cssText = 'position:fixed;left:0;right:0;bottom:0;z-index:99999;padding:14px 24px;font:600 22px/1.3 system-ui,sans-serif;' +
        'color:#fff;background:rgba(20,24,36,.92);border-top:3px solid #ff9830;text-align:center';
      document.body.appendChild(el);
    }
    el.textContent = t;
  }, text);
}

(async () => {
  fs.mkdirSync(outDir, { recursive: true });
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM || '/usr/bin/chromium', args: ['--no-sandbox'] });
  const ctx = await browser.newContext({ viewport: { width: W, height: H }, recordVideo: { dir: outDir, size: { width: W, height: H } } });
  const page = await ctx.newPage();
  for (const step of tour) {
    await page.goto(`${base}/d/fake-data-gen${step.url}`, { waitUntil: 'networkidle' });
    await page.waitForTimeout(2500); // let the panels paint before the caption goes up
    await caption(page, step.text);
    await page.waitForTimeout(step.hold * 1000);
  }
  const video = page.video();
  await ctx.close();
  const webm = path.join(outDir, 'fake-data-gen-demo.webm');
  fs.renameSync(await video.path(), webm);
  await browser.close();
  try {
    execFileSync('ffmpeg', ['-y', '-loglevel', 'error', '-i', webm, '-c:v', 'libx264', '-pix_fmt', 'yuv420p', '-crf', '23', webm.replace(/\.webm$/, '.mp4')]);
  } catch (e) { console.log('ffmpeg not available or failed, keeping the webm only'); }
  console.log('written to', outDir);
})();
