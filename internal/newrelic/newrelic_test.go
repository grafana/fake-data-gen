package newrelic

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
)

func feed(t *testing.T, url string, seed uint64) *Feed {
	t.Helper()
	f, err := NewFeed(Config{BaseURL: url, AccountID: "42", APIKey: "key", Clock: &clock.Fixed{T: time.UnixMilli(1_700_000_000_500)},
		Rng: rand.New(rand.NewPCG(seed, seed)), Interval: 15 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestCredentialsRequired(t *testing.T) {
	for _, c := range []Config{{}, {AccountID: "1"}, {APIKey: "k"}} {
		if _, err := NewFeed(c); err == nil {
			t.Errorf("%+v: expected error", c)
		}
	}
}

func TestMetricsShape(t *testing.T) {
	ms := feed(t, "", 1).Metrics()
	if len(ms) != 54 {
		t.Fatalf("len = %d", len(ms))
	}
	first := ms[0]
	if first["eventType"] != "cpu" || first["host"] != "backend_01" || first["datacenter"] != "Europe" || first["timestamp"] != 1_700_000_000.5 {
		t.Errorf("first = %v", first)
	}
	if ms[1]["datacenter"] != "America" || ms[2]["datacenter"] != "Asia" || ms[3]["host"] != "backend_02" {
		t.Error("iteration order must be metric > server > datacenter")
	}
	if ms[18]["eventType"] != "memory" || ms[36]["eventType"] != "disk" {
		t.Error("metric blocks of 18")
	}
}

// Servers of one datacenter share a walk (state is keyed by metric and datacenter), so within one tick the six backend
// servers in Europe advance the same value in sequence.
func TestServersShareWalkPerDatacenter(t *testing.T) {
	ms := feed(t, "", 2).Metrics()
	var europe []float64
	for _, m := range ms[:18] {
		if m["datacenter"] == "Europe" {
			europe = append(europe, m["value"].(float64))
		}
	}
	prev := 10.0
	for i, v := range europe {
		if d := math.Abs(v - prev); d > 2.5 {
			t.Fatalf("step %d moved %v (variation 5 allows 2.5)", i, d)
		}
		prev = v
	}
}

func TestWalkStaysWithinBounds(t *testing.T) {
	f := feed(t, "", 3)
	for i := 0; i < 20000; i++ {
		v := f.step("cpu_x", 0, 100, 10, 5)
		if v < 0 || v > 100 {
			t.Fatalf("iteration %d: %v escaped [0,100]", i, v)
		}
	}
	// a start outside the range is pulled back only by reversal, never clamped silently: reversal of a rejected step
	f2 := feed(t, "", 4)
	f2.data["m"] = 100
	for i := 0; i < 1000; i++ {
		if v := f2.step("m", 0, 100, 100, 50); v > 100 || v < 0 {
			t.Fatalf("v=%v", v)
		}
	}
}

func TestEventProbability(t *testing.T) {
	f := feed(t, "", 5)
	const n = 200000
	fired := 0
	kinds := map[any]int{}
	for i := 0; i < n; i++ {
		if ev := f.MaybeEvent(); ev != nil {
			fired++
			kinds[ev[0]["eventType"]]++
			if ev[0]["timestamp"] != 1_700_000_000.5 || ev[0]["message"] == nil {
				t.Fatalf("event = %v", ev[0])
			}
		}
	}
	if rate := float64(fired) / n; math.Abs(rate-EventProbability) > 0.002 {
		t.Errorf("event rate %v, want about %v", rate, EventProbability)
	}
	// 4 equally likely events: cpu, disk, deploy x2
	// deploy has two of the four slots, so it should be roughly twice as frequent as cpu
	if r := float64(kinds["deploy"]) / float64(kinds["cpu"]); r < 1.5 || r > 2.5 {
		t.Errorf("deploy/cpu ratio %v, want about 2 (%v)", r, kinds)
	}
	if kinds["cpu"] == 0 || kinds["disk"] == 0 || kinds["deploy"] == 0 {
		t.Errorf("every event type should occur: %v", kinds)
	}
}

func TestEventsDoNotMutateTheTemplates(t *testing.T) {
	f := feed(t, "", 6)
	for i := 0; i < 5000; i++ {
		f.MaybeEvent()
	}
	for _, e := range events {
		if _, ok := e["timestamp"]; ok {
			t.Fatal("template event was mutated")
		}
	}
}

func TestRunPostsToInsightsAPI(t *testing.T) {
	var mu sync.Mutex
	var gotPaths []string
	var gotKeys []string
	var sizes []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var arr []map[string]any
		if err := json.Unmarshal(b, &arr); err != nil {
			t.Errorf("body is not a JSON array: %v", err)
		}
		mu.Lock()
		gotPaths = append(gotPaths, r.URL.Path)
		gotKeys = append(gotKeys, r.Header.Get("X-Insert-Key"))
		sizes = append(sizes, len(arr))
		mu.Unlock()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_ = feed(t, srv.URL, 7).Run(ctx)
	mu.Lock()
	defer mu.Unlock()
	if len(gotPaths) < 3 {
		t.Fatalf("only %d posts", len(gotPaths))
	}
	for i := range gotPaths {
		if gotPaths[i] != "/v1/accounts/42/events" || gotKeys[i] != "key" {
			t.Fatalf("post %d: %s key=%q", i, gotPaths[i], gotKeys[i])
		}
	}
	if sizes[0] != 54 {
		t.Errorf("first post has %d events", sizes[0])
	}
}
