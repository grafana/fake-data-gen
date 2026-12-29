// Package influx08 ports the InfluxDB 0.8 feed (/db/site/series JSON API).
//
// Like Node it always talks to http://localhost:8086 (ignoring --server and --port) and only writes the 17 random-walk series;
// the derivative and log writers were commented out in the original.
package influx08

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/grafana/fake-data-gen/internal/runner"
	"github.com/grafana/fake-data-gen/internal/walk"
)

// Series is one 0.8 write body element.
type Series struct {
	Name    string      `json:"name"`
	Columns []string    `json:"columns"`
	Points  [][]float64 `json:"points"`
}

type spec struct {
	name      string
	start     float64
	variation float64
}

// The tags of the Node calls were never used by the 0.8 body, so only the (name, start, variation) triples matter.
var specs = []spec{
	{"logins.count", 100, 2}, {"logins.count", 100, 2}, {"logins.count", 100, 2}, {"logins.count", 100, 2},
	{"logins.count", 100, 2}, {"logins.count", 100, 2}, {"logins.count", 100, 2}, {"logins.count", 100, 2},
	{"logins.count", 100, 2}, {"logins.count", 100, 2},
	{"cpu", 100, 2}, {"cpu", 100, 2}, {"cpu", 100, 2},
	{"payment.started", 1000, 5}, {"payment.started", 1000, 5},
	{"payment.ended", 1000, 5}, {"payment.ended", 1000, 5},
}

// Config configures the feed.
type Config struct {
	BaseURL  string
	Client   *http.Client
	Rng      *rand.Rand
	Interval time.Duration // 10 s in production
}

// Feed produces the series.
type Feed struct {
	cfg    Config
	walker *walk.Walker
}

// NewFeed applies defaults.
func NewFeed(cfg Config) *Feed {
	if cfg.BaseURL == "" {
		cfg.BaseURL = "http://localhost:8086"
	}
	if cfg.Interval == 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Client == nil {
		cfg.Client = runner.HTTPClient()
	}
	return &Feed{cfg: cfg, walker: walk.New(cfg.Rng)}
}

// Tick returns one write body per series (each is posted separately).
func (f *Feed) Tick() []Series {
	out := make([]Series, len(specs))
	for i, s := range specs {
		v := f.walker.Step(s.name, s.start, s.variation)
		out[i] = Series{Name: s.name, Columns: []string{"value", "one-minute"}, Points: [][]float64{{v, v}}}
	}
	return out
}

// Run posts every Interval until ctx is cancelled.
func (f *Feed) Run(ctx context.Context) error {
	log.Printf("writing to influxdb 0.8 at %s every %v", f.cfg.BaseURL, f.cfg.Interval)
	runner.Every(ctx, f.cfg.Interval, func() {
		for _, s := range f.Tick() {
			// the 0.8 API takes a JSON array of series
			b, _ := json.Marshal([]Series{s})
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.cfg.BaseURL+"/db/site/series?u=grafana&p=grafana", bytes.NewReader(b))
			if err != nil {
				runner.LogErr(ctx, "writing influxdb metric error", err)
				continue
			}
			req.Header.Set("Content-Type", "application/json")
			resp, err := f.cfg.Client.Do(req)
			if err != nil {
				runner.LogErr(ctx, "writing influxdb metric error", err)
				continue
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode >= 300 {
				runner.LogErr(ctx, "writing influxdb metric error", fmt.Errorf("%s", resp.Status))
			}
		}
	})
	return ctx.Err()
}
