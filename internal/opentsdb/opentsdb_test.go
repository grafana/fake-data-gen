package opentsdb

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
)

func feed(url string) *Feed {
	return NewFeed(Config{BaseURL: url, Clock: &clock.Fixed{T: time.UnixMilli(1_700_000_000_123)}, Rng: rand.New(rand.NewPCG(9, 9)), Interval: 20 * time.Millisecond})
}

func TestTick(t *testing.T) {
	puts, ann := feed("").Tick()
	if len(puts) != 9 {
		t.Fatalf("len = %d", len(puts))
	}
	for _, p := range puts {
		if p.Timestamp != 1_700_000_000_123 {
			t.Errorf("timestamp %d is not in milliseconds of the clock", p.Timestamp)
		}
		if p.Tags["source"] == "" || p.Tags["hostname"] == "" {
			t.Errorf("missing tags: %+v", p)
		}
	}
	if ann.StartTime != 1_700_000_000.123 || ann.Description != "global annotation" {
		t.Errorf("annotation = %+v", ann)
	}
}

func TestJSONShape(t *testing.T) {
	puts, ann := feed("").Tick()
	b, _ := json.Marshal(puts[0])
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"metric", "timestamp", "value", "tags"} {
		if _, ok := m[k]; !ok {
			t.Errorf("put missing %q: %s", k, b)
		}
	}
	b, _ = json.Marshal(ann)
	m = nil
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"startTime", "description", "notes"} {
		if _, ok := m[k]; !ok {
			t.Errorf("annotation missing %q: %s", k, b)
		}
	}
}

func TestRun(t *testing.T) {
	var mu sync.Mutex
	paths := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !json.Valid(b) || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("bad request to %s: %s", r.URL.Path, b)
		}
		mu.Lock()
		paths[r.URL.Path]++
		mu.Unlock()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_ = feed(srv.URL).Run(ctx)
	mu.Lock()
	defer mu.Unlock()
	if paths["/api/annotation"] < 2 || paths["/api/put"] < 9*2 || paths["/api/put"]%9 > 9 {
		t.Fatalf("paths = %v", paths)
	}
}
