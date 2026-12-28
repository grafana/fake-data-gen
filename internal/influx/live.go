package influx

import (
	"context"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/grafana/fake-data-gen/internal/jsnum"
	"github.com/grafana/fake-data-gen/internal/runner"
	"github.com/grafana/fake-data-gen/internal/walk"
)

const (
	database = "site"
	user     = "grafana"
	password = "grafana"
)

// Config configures the live feed.
type Config struct {
	BaseURL string // e.g. http://localhost:8086
	Client  *http.Client
	Rng     *rand.Rand
	// Interval between metric ticks (10 s in production).
	Interval time.Duration
	// MaxLogDelay bounds the random wait between log entries (900 s in production).
	MaxLogDelay time.Duration
}

// SetupStatements are the InfluxQL statements run once at startup, in order.
func SetupStatements() []string {
	return []string{
		"CREATE USER grafana WITH PASSWORD 'grafana' WITH ALL PRIVILEGES",
		"CREATE DATABASE site",
		"CREATE RETENTION POLICY bar ON site DURATION 1d REPLICATION 1 DEFAULT",
		`CREATE RETENTION POLICY "1m_avg" ON site DURATION 10d REPLICATION 1`,
		`CREATE RETENTION POLICY "5m_avg" ON site DURATION 100d REPLICATION 1`,
		`CREATE CONTINUOUS QUERY "1m_avg"
      ON site
      BEGIN
      SELECT mean(value) as value
      INTO "1m_avg".:measurement
      FROM /.*/
      GROUP BY time(1m), *
      END`,
		`CREATE CONTINUOUS QUERY "5m_avg"
      ON site
      BEGIN
      SELECT mean(value) as value
      INTO "5m_avg".:measurement
      FROM /.*/
      GROUP BY time(5m), *
      END`,
	}
}

type series struct {
	name      string
	tags      map[string]string
	start     float64
	variation float64
}

func geo(source, host, dc, hash string, lat, lon float64) map[string]string {
	return map[string]string{"source": source, "hostname": host, "datacenter": dc, "geohash": hash,
		"latitude": jsnum.Format(lat), "longitude": jsnum.Format(lon)}
}

func plain(source, host, dc string) map[string]string {
	return map[string]string{"source": source, "hostname": host, "datacenter": dc}
}

// walks lists the random-walk series written on every tick, in the order the Node app wrote them.
func walks() []series {
	return []series{
		{"logins.count", geo("backend", "10.1.100.1", "America", "9wvfgzurfzb", 42.1497, -74.9384), 100, 2},
		{"logins.count", geo("backend", "10.1.100.10", "America", "dre33fzyxcrz", 38.4199, -117.1219), 100, 2},
		{"logins.count", geo("backend", "server1", "America", "dr199bpvpcru", 40.3736, -82.7755), 100, 2},
		{"logins.count", geo("backend", "server2", "America", "9yy21uzzxypg", 47.3917, -121.5708), 100, 2},
		{"logins.count", geo("backend", "server3", "Europe", "gc6j7crvrcpf", 46.151241, 14.995463), 100, 2},
		{"logins.count", geo("backend", "asd/ space/ metric", "Europe", "u6g9zuxvxypv", 60.128161, 18.643501), 100, 2},
		{"logins.count", geo("backend", `asd2\ asd\1`, "Europe", "gbsuv7ztq111", 53.41291, -8.24389), 100, 2},
		{"logins.count", geo("backend", "server4", "Europe", "gcp03b022111", 45.1, 15.2), 100, 2},
		{"logins.count", geo("backend", `server\5`, "Asia", "tgcpegxbpbzu", 22.396428, 114.109497), 100, 2},
		{"logins.count", geo("backend", "server/7", "Africa", "kd3ezvxvxypc", -4.038333, 21.758664), 100, 2},
		{"logins.count", geo("site", "server1", "America", "tz4vytepg111", 36.1700, -119.7462), 100, 2},
		{"logins.count", geo("site", "server2", "America", "wjms0jyr5111", 61.3850, -152.2683), 100, 2},
		{"cpu", geo("site", "server1", "America", "wj7c61wnv111", 44.2563, -89.6385), 100, 2},
		{"cpu", geo("site", "server2", "America", "tz6h548nc111", 27.8333, -81.7170), 100, 2},
		{"cpu", geo("site", "server2", "America", "wr50zpuhj111", 38.8964, -77.0262), 100, 2},
		{"payment.started", plain("frontend", "server2", "America"), 1000, 5},
		{"payment.started", plain("frontend", "server1", "America"), 1000, 5},
		{"payment.ended", plain("frontend", "server1", "America"), 1000, 5},
		{"payment.ended", plain("frontend", "server1", "America"), 1000, 5},
	}
}

// Feed holds the state of the running feed.
type Feed struct {
	cfg        Config
	walker     *walk.Walker
	derivative float64
	logCount   int
}

// NewFeed returns a feed; Run drives it.
func NewFeed(cfg Config) *Feed {
	if cfg.Interval == 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.MaxLogDelay == 0 {
		cfg.MaxLogDelay = 900 * time.Second
	}
	if cfg.Client == nil {
		cfg.Client = runner.HTTPClient()
	}
	return &Feed{cfg: cfg, walker: walk.New(cfg.Rng)}
}

// TickPoints advances every series once and returns the points to write.
func (f *Feed) TickPoints() []Point {
	ws := walks()
	pts := make([]Point, 0, len(ws)+1)
	for _, w := range ws {
		v := f.walker.Step(w.name, w.start, w.variation)
		pts = append(pts, Point{Measurement: w.name, Tags: w.tags, Fields: []Field{{"value", v}}})
	}
	f.derivative += 100
	return append(pts, Point{Measurement: "derivative", Fields: []Field{{"value", f.derivative}}})
}

// LogPoint returns the next "logs" entry.
func (f *Feed) LogPoint() Point {
	f.logCount++
	return Point{
		Measurement: "logs",
		Tags:        map[string]string{"type": "deploy", "server": "server-01"},
		Fields: []Field{
			{"message", "deployed app"},
			{"description", fmt.Sprintf("influxdb log entry: %d", f.logCount)},
			{"more", "more text"},
			{"tags_csv", "deploy,server1"},
			{"unescaped", "breaking <br /> the <br /> row <br />"},
			{"detail", "For more see <a href='http://google.com' target='_blank'>Incident Report</a>"},
		},
	}
}

func (f *Feed) query(ctx context.Context, q string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.cfg.BaseURL+"/query?q="+url.QueryEscape(q), nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(user, password)
	return f.do(req)
}

func (f *Feed) write(ctx context.Context, pts []Point) error {
	u := fmt.Sprintf("%s/write?db=%s&u=%s&p=%s", f.cfg.BaseURL, database, user, password)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(EncodeAll(pts)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	return f.do(req)
}

func (f *Feed) do(req *http.Request) error {
	resp, err := f.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s: %s", req.Method, req.URL.Path, resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

// waitReady polls /ping until the server answers. (Improvement over Node, which ran setup once and gave up
// silently when influx was still starting.)
func (f *Feed) waitReady(ctx context.Context) error {
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, f.cfg.BaseURL+"/ping", nil)
		resp, err := f.cfg.Client.Do(req)
		if err == nil {
			resp.Body.Close()
			log.Printf("connected to influxdb at %s", f.cfg.BaseURL)
			return nil
		}
		log.Printf("waiting for influxdb at %s: %v", f.cfg.BaseURL, err)
		if !runner.Sleep(ctx, time.Second) {
			return ctx.Err()
		}
	}
}

// Run sets up the database and then writes until ctx is cancelled.
func (f *Feed) Run(ctx context.Context) error {
	if err := f.waitReady(ctx); err != nil {
		return err
	}
	for _, q := range SetupStatements() {
		if err := f.query(ctx, q); err != nil {
			runner.LogErr(ctx, "influx setup", err)
		}
	}

	log.Printf("influxdb ready, writing every %v", f.cfg.Interval)

	// math/rand/v2.Rand is not goroutine safe, so the log loop gets its own generator seeded from the main one.
	logRng := rand.New(rand.NewPCG(f.cfg.Rng.Uint64(), f.cfg.Rng.Uint64()))
	go func() { // log entries: one now, then after a random wait of up to MaxLogDelay, forever
		for {
			if err := f.write(ctx, []Point{f.LogPoint()}); err != nil {
				runner.LogErr(ctx, "writeLogEntry", err)
			}
			wait := runner.MillisFloor(logRng.Float64() * float64(f.cfg.MaxLogDelay/time.Millisecond))
			if !runner.Sleep(ctx, wait) {
				return
			}
		}
	}()

	runner.Every(ctx, f.cfg.Interval, func() {
		if err := f.write(ctx, f.TickPoints()); err != nil {
			runner.LogErr(ctx, "influx write", err)
		}
	})
	return ctx.Err()
}
