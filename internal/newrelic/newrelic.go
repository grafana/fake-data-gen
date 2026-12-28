// Package newrelic ports the New Relic Insights event feed.
package newrelic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/runner"
)

// EventProbability is the chance per tick that a random event is sent.
const EventProbability = 0.01

// DefaultBaseURL is the Insights collector.
const DefaultBaseURL = "https://insights-collector.newrelic.com"

// Config configures the feed.
type Config struct {
	BaseURL   string
	AccountID string
	APIKey    string
	Client    *http.Client
	Clock     clock.Clock
	Rng       *rand.Rand
	Interval  time.Duration // 1 s in production
	Verbose   bool          // print every event (Node did unconditionally, 54 lines per second)
}

type metricSpec struct {
	name                       string
	min, max, start, variation float64
}

var (
	metricSpecs = []metricSpec{
		{"cpu", 0, 100, 10, 5},
		{"memory", 0, 1000000000, 1000000, 100000000},
		{"disk", 0, 100000000000, 10000000000, 1000000000},
	}
	servers     = []string{"backend_01", "backend_02", "backend_03", "backend_04", "frontend_01", "frontend_02"}
	datacenters = []string{"Europe", "America", "Asia"}
	events      = []map[string]any{
		{"eventType": "cpu", "message": "CPU load too high"},
		{"eventType": "disk", "message": "Disk overloaded"},
		{"eventType": "deploy", "message": "App deployed", "app": "frontend", "description": "Application was successfully deployed"},
		{"eventType": "deploy", "message": "App deployed", "app": "backend", "description": "Application was successfully deployed"},
	}
)

// Feed produces events.
type Feed struct {
	cfg  Config
	data map[string]float64
}

// NewFeed validates credentials and applies defaults.
func NewFeed(cfg Config) (*Feed, error) {
	if cfg.AccountID == "" || cfg.APIKey == "" {
		return nil, errors.New("please, specify New Relic Insights API key and account ID (--apiKey, --accountId)")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.Interval == 0 {
		cfg.Interval = time.Second
	}
	if cfg.Client == nil {
		cfg.Client = runner.HTTPClient()
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.Real{}
	}
	return &Feed{cfg: cfg, data: map[string]float64{}}, nil
}

// step is the bounded random walk: a step that would leave [min, max] is reversed instead. State is keyed by metric and
// datacenter (not server), so the 6 servers of a datacenter share one walk, like in Node.
func (f *Feed) step(name string, min, max, start, variation float64) float64 {
	if f.data[name] == 0 {
		f.data[name] = start
	}
	add := f.cfg.Rng.Float64()*variation - variation/2
	if v := f.data[name] + add; v < min || v > max {
		f.data[name] -= add
	} else {
		f.data[name] += add
	}
	return f.data[name]
}

// Metrics returns the 54 metric events of one tick (3 metrics x 6 servers x 3 datacenters).
func (f *Feed) Metrics() []map[string]any {
	ts := float64(f.cfg.Clock.Now().UnixMilli()) / 1000
	out := make([]map[string]any, 0, len(metricSpecs)*len(servers)*len(datacenters))
	for _, m := range metricSpecs {
		for _, server := range servers {
			for _, dc := range datacenters {
				v := f.step(m.name+"_"+dc, m.min, m.max, m.start, m.variation)
				out = append(out, map[string]any{"eventType": m.name, "host": server, "datacenter": dc, "value": v, "timestamp": ts})
			}
		}
	}
	return out
}

// MaybeEvent returns the event for this tick, if one fires. Both random draws happen on every call, as in Node.
func (f *Feed) MaybeEvent() []map[string]any {
	fired := f.cfg.Rng.Float64() < EventProbability
	idx := int(f.cfg.Rng.Float64() * 4)
	if !fired {
		return nil
	}
	ev := make(map[string]any, 5)
	for k, v := range events[idx] {
		ev[k] = v
	}
	ev["timestamp"] = float64(f.cfg.Clock.Now().UnixMilli()) / 1000
	return []map[string]any{ev}
}

func (f *Feed) push(ctx context.Context, data []map[string]any) {
	b, err := json.Marshal(data)
	if err != nil {
		log.Printf("newrelic: %v", err)
		return
	}
	url := fmt.Sprintf("%s/v1/accounts/%s/events", f.cfg.BaseURL, f.cfg.AccountID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		runner.LogErr(ctx, "newrelic", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Insert-Key", f.cfg.APIKey)
	resp, err := f.cfg.Client.Do(req)
	if err != nil {
		runner.LogErr(ctx, "newrelic", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode >= 300 {
		runner.LogErr(ctx, "newrelic", fmt.Errorf("%s: %s", resp.Status, body))
	}
}

// Run sends metrics (and occasionally an event) every Interval until ctx is cancelled.
func (f *Feed) Run(ctx context.Context) error {
	log.Printf("sending metrics to new relic every %v", f.cfg.Interval)
	runner.Every(ctx, f.cfg.Interval, func() {
		metrics := f.Metrics()
		if f.cfg.Verbose {
			for _, m := range metrics {
				log.Printf("%v", m)
			}
		}
		f.push(ctx, metrics)
		if ev := f.MaybeEvent(); ev != nil {
			if f.cfg.Verbose {
				log.Printf("%v", ev[0])
			}
			f.push(ctx, ev)
		}
	})
	return ctx.Err()
}
