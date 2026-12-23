package elastic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"sync"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/jsnum"
	"github.com/grafana/fake-data-gen/internal/runner"
	"github.com/grafana/fake-data-gen/internal/walk"
)

// Config configures the feed.
type Config struct {
	BaseURL string // http://server:port
	Version Version
	Client  *http.Client
	Clock   clock.Clock
	Rng     *rand.Rand

	Interval     time.Duration // metric tick, 10 s in production
	RetryDelay   time.Duration // wait before reconnecting, 3 s in production
	MaxLogMillis float64       // upper bound for the (once-drawn) log interval, 50000 in production
}

// Feed writes metrics and logs.
type Feed struct {
	cfg        Config
	walker     *walk.Walker
	derivative float64
}

// NewFeed applies production defaults.
func NewFeed(cfg Config) *Feed {
	if cfg.Interval == 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.RetryDelay == 0 {
		cfg.RetryDelay = 3 * time.Second
	}
	if cfg.MaxLogMillis == 0 {
		cfg.MaxLogMillis = 50000
	}
	if cfg.Client == nil {
		cfg.Client = runner.HTTPClient()
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.Real{}
	}
	return &Feed{cfg: cfg, walker: walk.New(cfg.Rng)}
}

// IndexSuffix is moment's 'YYYY.MM.DD' in local time.
func IndexSuffix(t time.Time) string { return t.Format("2006.01.02") }

// RandomPoint ports generateRandomPoint, including its quirks: the latitude (in degrees) is used as radians for the
// longitude correction, and the result is "lat, lon" formatted like JS numbers.
func RandomPoint(latCenter, lonCenter, radiusMeters, u, v float64) string {
	rd := radiusMeters / 111300 // meters to degrees
	w := rd * math.Sqrt(u)
	t := 2 * math.Pi * v
	x := w * math.Cos(t)
	y := w * math.Sin(t)
	xp := x / math.Cos(latCenter)
	return jsnum.Format(y+latCenter) + ", " + jsnum.Format(xp+lonCenter)
}

type walkSpec struct {
	name      string
	tags      map[string]string
	variation float64
}

func tg(source, host string) map[string]string {
	return map[string]string{"source": source, "hostname": host}
}

var walks = []walkSpec{
	{"logins.count", tg("backend", "server1"), 2},
	{"logins.count", tg("backend", "server2"), 2},
	{"logins.count", tg("backend", "server3"), 2},
	{"logins.count", tg("backend", "server/4"), 2},
	{"logins.count", tg("backend", "server-5"), 2},
	{"logins.count", tg("site", "server1"), 2},
	{"logins.count", tg("site", "server 20"), 2},
	{"logins.count", tg("site", `server"21`), 2},
	{"cpu", tg("site", "server1"), 2},
	{"cpu", tg("site", "server2"), 2},
	{"erratic", tg("site", "server2"), 20},
}

// Doc is one document to index.
type Doc struct {
	Index string
	Type  string
	Body  map[string]any
}

// MetricDocs advances the feed one tick and returns the documents (11 random walks and the derivative), in order.
func (f *Feed) MetricDocs() []Doc {
	now := f.cfg.Clock.Now()
	index := "metrics-" + IndexSuffix(now)
	ms := now.UnixMilli()
	docs := make([]Doc, 0, len(walks)+1)

	for _, w := range walks {
		value := f.walker.Step(w.name, 100, w.variation)
		lat, lon := f.cfg.Rng.Float64()*50, f.cfg.Rng.Float64()*50
		u, v := f.cfg.Rng.Float64(), f.cfg.Rng.Float64()
		body := map[string]any{
			"@metric":    w.name,
			"@timestamp": ms,
			"@value":     value,
			"@tags":      w.tags,
			"@location":  RandomPoint(lat, lon, 100, u, v),
		}
		for k, val := range w.tags {
			body["@"+k] = val
		}
		docs = append(docs, Doc{index, f.cfg.Version.MetricType(), body})
	}

	f.derivative += 100
	docs = append(docs, Doc{index, f.cfg.Version.MetricType(), map[string]any{
		"@metric": "derivative", "@timestamp": ms, "@value": f.derivative,
	}})
	return docs
}

// LogDoc returns the fixed deploy log entry.
func (f *Feed) LogDoc() Doc {
	now := f.cfg.Clock.Now()
	return Doc{"logs-" + IndexSuffix(now), f.cfg.Version.LogType(), map[string]any{
		"@message":          "Deployed website",
		"@timestamp":        now.UnixMilli(),
		"tags":              []string{"deploy", "website-01"},
		"description":       "Torkel deployed website",
		"coordinates":       map[string]any{"latitude": 12, "longitude": 121, "level": map[string]any{"depth": 3, "coolnes": "very"}},
		"long":              "asdsaa asdas dasdas dasdasdas asdaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa asdasdasdasdasdasdas asd",
		"unescaped-content": "breaking <br /> the <br /> row",
	}}
}

func (f *Feed) send(ctx context.Context, method, path string, body any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, f.cfg.BaseURL+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := f.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, msg)
	}
	return nil
}

func (f *Feed) index(ctx context.Context, d Doc) error {
	return f.send(ctx, http.MethodPost, "/"+d.Index+"/"+d.Type, d.Body)
}

// setup waits for Elasticsearch, then installs both templates. It retries every RetryDelay until it works
// (Node gave up for good if the template PUT failed).
func (f *Feed) setup(ctx context.Context) error {
	for {
		err := f.send(ctx, http.MethodGet, "/", nil)
		if err != nil {
			log.Printf("Error connecting ES, waiting for %v: %v", f.cfg.RetryDelay, err)
		} else {
			log.Println("Successfully connected to ES")
			if err = f.send(ctx, http.MethodPut, "/_template/metrics", MetricsTemplate(f.cfg.Version)); err != nil {
				log.Printf("template mapping error: %v", err)
			} else if err = f.send(ctx, http.MethodPut, "/_template/logs", LogsTemplate(f.cfg.Version)); err != nil {
				log.Printf("template mapping error: %v", err)
			} else {
				log.Println("templates created")
				return nil
			}
		}
		if !runner.Sleep(ctx, f.cfg.RetryDelay) {
			return ctx.Err()
		}
	}
}

// Run feeds data until ctx is cancelled. The first failed write stops both writers and starts over from the connection
// check (the recovery action of the Node app).
func (f *Feed) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		if err := f.setup(ctx); err != nil {
			return err
		}
		f.feed(ctx)
	}
	return ctx.Err()
}

func (f *Feed) feed(ctx context.Context) {
	log.Println("Starting data feeding")
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var once sync.Once
	recover := func() { once.Do(func() { log.Println("Running recovery action"); cancel() }) }

	// setInterval(writeLogEntry, Math.random() * 50000): the delay is drawn once and then used as a fixed period.
	logEvery := runner.MillisFloor(f.cfg.Rng.Float64() * f.cfg.MaxLogMillis)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		runner.Every(runCtx, f.cfg.Interval, func() {
			for _, d := range f.MetricDocs() {
				if err := f.index(runCtx, d); err != nil {
					runner.LogErr(runCtx, "Metric write error", err)
					recover()
					return
				}
			}
		})
	}()
	go func() {
		defer wg.Done()
		runner.Every(runCtx, logEvery, func() {
			if err := f.index(runCtx, f.LogDoc()); err != nil {
				runner.LogErr(runCtx, "Log write error", err)
				recover()
			}
		})
	}()
	wg.Wait()
}
