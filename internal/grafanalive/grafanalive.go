// Package grafanalive ports the Grafana Live stream feeder.
//
// QUIRK KEPT FROM NODE: randomWalk('payments') and randomWalk('logins') were called without start or variation, so
// the walk value was undefined + NaN = NaN, which JSON.stringify turns into null. Every datapoint the Node app ever
// sent therefore had a null value. That wire behaviour is preserved here (see Value); say the word and it becomes a
// real walk. The base URL is also fixed to http://localhost (port 80) like Node, ignoring --server/--port.
package grafanalive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/runner"
)

// Config configures the feed.
type Config struct {
	BaseURL  string
	Client   *http.Client
	Clock    clock.Clock
	Interval time.Duration // 2 s in production
}

// Push is the /grafana/api/streams/push body.
type Push struct {
	Stream string   `json:"stream"`
	Series []Series `json:"series"`
}

// Series is one pushed series.
type Series struct {
	Name       string   `json:"name"`
	Delta      bool     `json:"delta"`
	Datapoints [][2]any `json:"datapoints"`
}

// Build returns the body for one stream at time now. Value is nil, i.e. JSON null (see package comment).
func Build(name string, now time.Time) Push {
	return Push{
		Stream: "fake." + name,
		Series: []Series{{Name: name, Delta: true, Datapoints: [][2]any{{now.UnixMilli(), nil}}}},
	}
}

// Run pushes "payments" then "logins" every Interval until ctx is cancelled.
func Run(ctx context.Context, cfg Config) error {
	if cfg.Interval == 0 {
		cfg.Interval = 2 * time.Second
	}
	if cfg.Client == nil {
		cfg.Client = runner.HTTPClient()
	}
	if cfg.Clock == nil {
		cfg.Clock = clock.Real{}
	}
	log.Println("Starting Grafana Live Fake Data Feeder")

	push := func(name string) error {
		b, err := json.Marshal(Build(name, cfg.Clock.Now()))
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+"/grafana/api/streams/push", bytes.NewReader(b))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth("admin", "admin")
		resp, err := cfg.Client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		if resp.StatusCode >= 300 {
			return fmt.Errorf("push %s: %s", name, resp.Status)
		}
		return nil
	}

	runner.Every(ctx, cfg.Interval, func() {
		for _, n := range []string{"payments", "logins"} {
			if err := push(n); err != nil {
				runner.LogErr(ctx, "writing grafana live error", err)
			}
		}
	})
	return ctx.Err()
}
