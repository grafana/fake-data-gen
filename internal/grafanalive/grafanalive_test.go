package grafanalive

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
)

func TestBuildMatchesNodeWireFormat(t *testing.T) {
	b, err := json.Marshal(Build("payments", time.UnixMilli(1_700_000_000_000)))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"stream":"fake.payments","series":[{"name":"payments","delta":true,"datapoints":[[1700000000000,null]]}]}`
	if string(b) != want {
		t.Fatalf("got  %s\nwant %s", b, want)
	}
}

func TestRun(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "admin" || p != "admin" || r.URL.Path != "/grafana/api/streams/push" {
			t.Errorf("bad request: %s auth=%v", r.URL.Path, ok)
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	_ = Run(ctx, Config{BaseURL: srv.URL, Clock: &clock.Fixed{T: time.UnixMilli(5)}, Interval: 20 * time.Millisecond})
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 4 {
		t.Fatalf("got %d pushes", len(bodies))
	}
	if !json.Valid([]byte(bodies[0])) || bodies[0][:30] != `{"stream":"fake.payments","ser` || bodies[1][:27] != `{"stream":"fake.logins","se` {
		t.Fatalf("order/shape: %q %q", bodies[0], bodies[1])
	}
}
