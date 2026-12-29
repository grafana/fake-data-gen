package influx

import (
	"context"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEncode(t *testing.T) {
	tests := []struct {
		name string
		p    Point
		want string
	}{
		{"no tags", Point{Measurement: "derivative", Fields: []Field{{"value", 100.0}}}, "derivative value=100"},
		{"tags sorted", Point{Measurement: "cpu", Tags: map[string]string{"source": "site", "hostname": "s1"}, Fields: []Field{{"value", 1.5}}}, "cpu,hostname=s1,source=site value=1.5"},
		{"escapes spaces, commas, equals in tags", Point{Measurement: "m", Tags: map[string]string{"a b": "c,d=e"}, Fields: []Field{{"value", 1.0}}}, `m,a\ b=c\,d\=e value=1`},
		{"escapes measurement", Point{Measurement: "my metric,x", Fields: []Field{{"v", 1.0}}}, `my\ metric\,x v=1`},
		{"backslashes in tag values are kept", Point{Measurement: "m", Tags: map[string]string{"h": `asd2\ asd\1`}, Fields: []Field{{"v", 1.0}}}, `m,h=asd2\\ asd\1 v=1`},
		{"string fields are quoted and escaped", Point{Measurement: "logs", Fields: []Field{{"message", `say "hi"\`}, {"n", 2.0}}}, `logs message="say \"hi\"\\",n=2`},
		{"negative and fractional", Point{Measurement: "m", Fields: []Field{{"v", -0.000001}}}, "m v=-0.000001"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.p.Encode(); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestEncodeUnsupportedFieldPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	Point{Measurement: "m", Fields: []Field{{"v", 1}}}.Encode()
}

func newFeed(url string) *Feed {
	return NewFeed(Config{BaseURL: url, Rng: rand.New(rand.NewPCG(1, 2)), Interval: 20 * time.Millisecond, MaxLogDelay: 50 * time.Millisecond})
}

func TestTickPointsShape(t *testing.T) {
	f := newFeed("http://unused")
	pts := f.TickPoints()
	if len(pts) != 20 { // 19 random walks + derivative
		t.Fatalf("len = %d", len(pts))
	}
	counts := map[string]int{}
	for _, p := range pts {
		counts[p.Measurement]++
	}
	want := map[string]int{"logins.count": 12, "cpu": 3, "payment.started": 2, "payment.ended": 2, "derivative": 1}
	for k, v := range want {
		if counts[k] != v {
			t.Errorf("%s: %d points, want %d", k, counts[k], v)
		}
	}
	if d := pts[len(pts)-1]; d.Measurement != "derivative" || d.Fields[0].V.(float64) != 100 {
		t.Errorf("derivative = %+v", d)
	}
	if d := f.TickPoints(); d[len(d)-1].Fields[0].V.(float64) != 200 {
		t.Error("derivative must grow by 100 per tick")
	}
	// geo tags are formatted the way JS stringifies numbers
	if got := pts[0].Tags["latitude"]; got != "42.1497" {
		t.Errorf("latitude = %q", got)
	}
	if got := pts[4].Tags["longitude"]; got != "14.995463" {
		t.Errorf("longitude = %q", got)
	}
}

// Series that share a measurement name share one running value (a Node quirk kept on purpose), so the 12 logins.count
// points of a single tick form a chain of steps of at most +-1.
func TestSharedWalkWithinTick(t *testing.T) {
	f := newFeed("http://unused")
	pts := f.TickPoints()
	prev := 100.0
	for i := 0; i < 12; i++ {
		v := pts[i].Fields[0].V.(float64)
		if d := v - prev; d < -1 || d >= 1 {
			t.Fatalf("step %d = %v", i, d)
		}
		prev = v
	}
}

func TestLogPoint(t *testing.T) {
	f := newFeed("http://unused")
	a, b := f.LogPoint(), f.LogPoint()
	if a.Measurement != "logs" || a.Tags["type"] != "deploy" {
		t.Fatalf("%+v", a)
	}
	if got := a.Fields[1].V; got != "influxdb log entry: 1" {
		t.Errorf("first description = %v", got)
	}
	if got := b.Fields[1].V; got != "influxdb log entry: 2" {
		t.Errorf("second description = %v", got)
	}
	if !strings.Contains(a.Encode(), `type=deploy`) || !strings.Contains(a.Encode(), `more="more text"`) {
		t.Errorf("encoded = %s", a.Encode())
	}
}

func TestSetupStatements(t *testing.T) {
	st := SetupStatements()
	if len(st) != 7 || !strings.HasPrefix(st[0], "CREATE USER grafana") || st[1] != "CREATE DATABASE site" {
		t.Fatalf("%q", st)
	}
	for _, s := range st[2:5] {
		if !strings.HasPrefix(s, "CREATE RETENTION POLICY") {
			t.Errorf("unexpected %q", s)
		}
	}
	for _, s := range st[5:] {
		if !strings.Contains(s, "CONTINUOUS QUERY") || !strings.Contains(s, "mean(value) as value") {
			t.Errorf("unexpected %q", s)
		}
	}
}

func TestRunAgainstServer(t *testing.T) {
	var mu sync.Mutex
	var queries []string
	var writes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/ping":
			w.WriteHeader(http.StatusNoContent)
		case "/query":
			if u, p, ok := r.BasicAuth(); !ok || u != "grafana" || p != "grafana" {
				t.Errorf("query without basic auth")
			}
			queries = append(queries, r.URL.Query().Get("q"))
		case "/write":
			if r.URL.Query().Get("db") != "site" {
				t.Errorf("db = %q", r.URL.Query().Get("db"))
			}
			b, _ := io.ReadAll(r.Body)
			writes = append(writes, string(b))
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_ = newFeed(srv.URL).Run(ctx)

	mu.Lock()
	defer mu.Unlock()
	if len(queries) != 7 || queries[1] != "CREATE DATABASE site" {
		t.Fatalf("queries = %q", queries)
	}
	var metricBodies, logBodies int
	for _, w := range writes {
		switch {
		case strings.HasPrefix(w, "logs,"):
			logBodies++
		case strings.Contains(w, "derivative value="):
			metricBodies++
			if n := strings.Count(w, "\n") + 1; n != 20 {
				t.Errorf("tick body has %d lines", n)
			}
		}
	}
	if metricBodies < 3 || logBodies < 2 {
		t.Fatalf("metric writes %d, log writes %d (of %d)", metricBodies, logBodies, len(writes))
	}
}
