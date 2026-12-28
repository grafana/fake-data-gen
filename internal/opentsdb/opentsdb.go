// Package opentsdb ports the OpenTSDB live feed (HTTP /api/put and /api/annotation).
package opentsdb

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

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/runner"
	"github.com/grafana/fake-data-gen/internal/walk"
)

// Config configures the feed. The Node app always used port 4242 regardless of --port; main keeps that.
type Config struct {
	BaseURL  string
	Client   *http.Client
	Clock    clock.Clock
	Rng      *rand.Rand
	Interval time.Duration // 10 s in production
}

// Put is the /api/put body.
type Put struct {
	Metric    string            `json:"metric"`
	Timestamp int64             `json:"timestamp"` // milliseconds, as Node sent it
	Value     float64           `json:"value"`
	Tags      map[string]string `json:"tags"`
}

// Annotation is the /api/annotation body.
type Annotation struct {
	StartTime   float64 `json:"startTime"` // seconds, fractional
	Description string  `json:"description"`
	Notes       string  `json:"notes"`
}

type series struct {
	name string
	tags map[string]string
}

func tags(source, host string) map[string]string {
	return map[string]string{"source": source, "hostname": host}
}

var seriesList = []series{
	{"logins.count", tags("backend", "server1")},
	{"logins.count", tags("backend", "server2")},
	{"logins.count", tags("backend", "server3")},
	{"logins.count", tags("backend", "server4")},
	{"logins.count", tags("site", "server1")},
	{"logins.count", tags("site", "server2")},
	{"cpu", tags("site", "server1")},
	{"cpu", tags("site", "server2")},
	{"cpu", tags("site", "server2")},
}

// Feed produces the data.
type Feed struct {
	cfg    Config
	walker *walk.Walker
}

// NewFeed returns a feed.
func NewFeed(cfg Config) *Feed {
	if cfg.Interval == 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Client == nil {
		cfg.Client = runner.HTTPClient()
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.Real{}
	}
	return &Feed{cfg: cfg, walker: walk.New(cfg.Rng)}
}

// Tick returns the puts and the annotation for one 10 s round. Walk state is keyed by metric name only (like Node).
func (f *Feed) Tick() ([]Put, Annotation) {
	now := f.cfg.Clock.Now()
	puts := make([]Put, 0, len(seriesList))
	for _, s := range seriesList {
		v := f.walker.Step(s.name, 100, 2)
		puts = append(puts, Put{Metric: s.name, Timestamp: now.UnixMilli(), Value: v, Tags: s.tags})
	}
	return puts, Annotation{
		StartTime:   float64(now.UnixMilli()) / 1000,
		Description: "global annotation",
		Notes:       "this is a global opentsdb annotation",
	}
}

func (f *Feed) post(ctx context.Context, path string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.cfg.BaseURL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s: %s", path, resp.Status)
	}
	return nil
}

// Run writes every Interval until ctx is cancelled.
func (f *Feed) Run(ctx context.Context) error {
	log.Printf("writing to opentsdb at %s every %v", f.cfg.BaseURL, f.cfg.Interval)
	runner.Every(ctx, f.cfg.Interval, func() {
		puts, ann := f.Tick()
		for _, p := range puts {
			if err := f.post(ctx, "/api/put", p); err != nil {
				runner.LogErr(ctx, "writing opentsdb metric", err)
			}
		}
		if err := f.post(ctx, "/api/annotation", ann); err != nil {
			runner.LogErr(ctx, "writing opentsdb annotation", err)
		}
	})
	return ctx.Err()
}
