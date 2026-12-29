package prom

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestEmptyRegistryStillHasHeaders(t *testing.T) {
	f := NewFeed(rand.New(rand.NewPCG(1, 1)))
	var b bytes.Buffer
	if err := f.Reg.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	want := "# HELP counters_logins Counters\n# TYPE counters_logins counter\n# HELP counters_requests Counters\n# TYPE counters_requests counter\n"
	if b.String() != want {
		t.Fatalf("got %q", b.String())
	}
}

func TestAddAccumulatesPerLabelSetInInsertionOrder(t *testing.T) {
	var r Registry
	c := r.NewCounter("ns", "hits", "help me")
	a := []Label{{"z", "1"}, {"a", "2"}}
	b := []Label{{"z", "1"}, {"a", "3"}}
	r.Add(c, a, 1.5)
	r.Add(c, b, 2)
	r.Add(c, a, -0.25)
	var out bytes.Buffer
	_ = r.WriteText(&out)
	want := "# HELP ns_hits help me\n# TYPE ns_hits counter\nns_hits{z=\"1\",a=\"2\"} 1.25\nns_hits{z=\"1\",a=\"3\"} 2\n"
	if out.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", out.String(), want)
	}
}

func TestNoNamespace(t *testing.T) {
	var r Registry
	c := r.NewCounter("", "plain", "h")
	r.Add(c, nil, 1)
	var out bytes.Buffer
	_ = r.WriteText(&out)
	if !strings.Contains(out.String(), "plain{} 1\n") {
		t.Fatalf("got %q", out.String())
	}
}

func TestTickCoversSixLabelSets(t *testing.T) {
	f := NewFeed(rand.New(rand.NewPCG(1, 1)))
	f.Tick()
	f.Tick()
	var b bytes.Buffer
	_ = f.Reg.WriteText(&b)
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	if len(lines) != 4+12 {
		t.Fatalf("%d lines:\n%s", len(lines), b.String())
	}
	if !strings.HasPrefix(lines[2], `counters_logins{server="backend-01",app="backend",geohash="9wvfgzurfzb"} `) {
		t.Errorf("first sample = %q", lines[2])
	}
	// requests grow by 100..110 per tick, so after two ticks each is in [200, 220)
	for _, l := range lines {
		if strings.HasPrefix(l, "counters_requests{") {
			var v float64
			if _, err := fmt.Sscan(l[strings.LastIndex(l, " ")+1:], &v); err != nil || v < 200 || v >= 220 {
				t.Errorf("requests sample out of range: %q", l)
			}
		}
	}
}

func TestServeMetrics(t *testing.T) {
	f := NewFeed(rand.New(rand.NewPCG(1, 1)))
	f.Interval = 10 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.ServeListener(ctx, ln) }()

	time.Sleep(100 * time.Millisecond)
	resp, err := http.Get("http://" + ln.Addr().String() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/plain; version=0.0.4" {
		t.Errorf("content-type = %q", ct)
	}
	if !strings.Contains(string(body), `counters_requests{server="webserver.03"`) {
		t.Errorf("body missing samples:\n%s", body)
	}
	resp, err = http.Get("http://" + ln.Addr().String() + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("unknown path status = %d", resp.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
