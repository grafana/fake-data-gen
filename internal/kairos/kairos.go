// Package kairos writes the same fake series as the OpenTSDB feed to KairosDB's REST API.
//
// The Node app declared --kairosdb but never implemented it (live_kairosdb was undefined and threw a ReferenceError), so this
// is new behaviour modelled on the OpenTSDB feed: POST /api/v1/datapoints with name, tags and [timestamp-ms, value] points.
package kairos

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/grafana/fake-data-gen/internal/opentsdb"
	"github.com/grafana/fake-data-gen/internal/runner"
)

// Metric is one element of the /api/v1/datapoints body.
type Metric struct {
	Name       string            `json:"name"`
	Datapoints [][2]float64      `json:"datapoints"`
	Tags       map[string]string `json:"tags"`
}

// Convert maps OpenTSDB puts to the KairosDB body.
func Convert(puts []opentsdb.Put) []Metric {
	out := make([]Metric, len(puts))
	for i, p := range puts {
		out[i] = Metric{Name: p.Metric, Datapoints: [][2]float64{{float64(p.Timestamp), p.Value}}, Tags: p.Tags}
	}
	return out
}

// Config configures the feed. KairosDB listens on 8080 by default.
type Config struct {
	BaseURL  string
	Client   *http.Client
	Feed     *opentsdb.Feed
	Interval time.Duration // 10 s
}

// Run posts every Interval until ctx is cancelled.
func Run(ctx context.Context, cfg Config) error {
	if cfg.Interval == 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Client == nil {
		cfg.Client = runner.HTTPClient()
	}
	runner.Every(ctx, cfg.Interval, func() {
		puts, _ := cfg.Feed.Tick()
		b, err := json.Marshal(Convert(puts))
		if err != nil {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+"/api/v1/datapoints", bytes.NewReader(b))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := cfg.Client.Do(req)
		if err != nil {
			runner.LogErr(ctx, "writing kairosdb metrics", err)
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		if resp.StatusCode >= 300 {
			runner.LogErr(ctx, "writing kairosdb metrics", fmt.Errorf("%s", resp.Status))
		}
	})
	return ctx.Err()
}
