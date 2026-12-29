package influx08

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
)

func TestTickShape(t *testing.T) {
	f := NewFeed(Config{Rng: rand.New(rand.NewPCG(1, 2))})
	s := f.Tick()
	if len(s) != 17 {
		t.Fatalf("len = %d", len(s))
	}
	b, _ := json.Marshal([]Series{s[0]})
	var back []map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	cols := back[0]["columns"].([]any)
	pts := back[0]["points"].([]any)[0].([]any)
	if back[0]["name"] != "logins.count" || cols[0] != "value" || cols[1] != "one-minute" || pts[0] != pts[1] {
		t.Fatalf("body = %s", b)
	}
	counts := map[string]int{}
	for _, x := range s {
		counts[x.Name]++
	}
	if counts["logins.count"] != 10 || counts["cpu"] != 3 || counts["payment.started"] != 2 || counts["payment.ended"] != 2 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestRun(t *testing.T) {
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var arr []Series
		if r.URL.Path != "/db/site/series" || r.URL.Query().Get("u") != "grafana" || r.URL.Query().Get("p") != "grafana" || json.Unmarshal(b, &arr) != nil || len(arr) != 1 {
			t.Errorf("bad request %s %s", r.URL.String(), b)
		}
		mu.Lock()
		n++
		mu.Unlock()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_ = NewFeed(Config{BaseURL: srv.URL, Rng: rand.New(rand.NewPCG(1, 2)), Interval: 20 * time.Millisecond}).Run(ctx)
	mu.Lock()
	defer mu.Unlock()
	if n < 17*2 {
		t.Fatalf("posts = %d", n)
	}
}
