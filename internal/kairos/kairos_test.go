package kairos

import (
	"context"
	"encoding/json"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/opentsdb"
)

func TestConvert(t *testing.T) {
	puts := []opentsdb.Put{{Metric: "cpu", Timestamp: 1700000000123, Value: 1.5, Tags: map[string]string{"host": "a"}}}
	b, _ := json.Marshal(Convert(puts))
	want := `[{"name":"cpu","datapoints":[[1700000000123,1.5]],"tags":{"host":"a"}}]`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

func TestRun(t *testing.T) {
	var mu sync.Mutex
	var bodies [][]Metric
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var ms []Metric
		if r.URL.Path != "/api/v1/datapoints" || json.Unmarshal(b, &ms) != nil {
			t.Errorf("bad request %s %s", r.URL.Path, b)
		}
		mu.Lock()
		bodies = append(bodies, ms)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	feed := opentsdb.NewFeed(opentsdb.Config{Clock: &clock.Fixed{T: time.UnixMilli(5000)}, Rng: rand.New(rand.NewPCG(1, 2))})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_ = Run(ctx, Config{BaseURL: srv.URL, Feed: feed, Interval: 20 * time.Millisecond})
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 2 || len(bodies[0]) != 9 {
		t.Fatalf("bodies = %d, first has %d metrics", len(bodies), len(bodies[0]))
	}
	for _, m := range bodies[0] {
		if len(m.Tags) == 0 {
			t.Errorf("KairosDB requires at least one tag: %+v", m)
		}
	}
}
