// Package prom serves the fake counters in the Prometheus text exposition format on /metrics.
//
// It replaces the abandoned prometheus-client npm package with ~100 lines and no dependencies. Output matches the
// old client: "# HELP" and "# TYPE" per metric (even before the first sample), label order as inserted, values
// formatted like JavaScript numbers, counters that may move down (the old walk passed negative increments).
package prom

import (
	"context"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/grafana/fake-data-gen/internal/jsnum"
	"github.com/grafana/fake-data-gen/internal/runner"
)

// Label is one label pair; order is preserved.
type Label struct{ Name, Value string }

type sample struct {
	labels []Label
	value  float64
}

// Counter is a labelled counter.
type Counter struct {
	name, help string
	index      map[string]int
	samples    []*sample
}

// Registry holds counters in registration order.
type Registry struct {
	mu       sync.Mutex
	counters []*Counter
}

// NewCounter registers a counter named namespace_name.
func (r *Registry) NewCounter(namespace, name, help string) *Counter {
	r.mu.Lock()
	defer r.mu.Unlock()
	full := name
	if namespace != "" {
		full = namespace + "_" + name
	}
	c := &Counter{name: full, help: help, index: map[string]int{}}
	r.counters = append(r.counters, c)
	return c
}

// Add adds by (which may be negative) to the sample with exactly these labels.
func (r *Registry) Add(c *Counter, labels []Label, by float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var kb strings.Builder
	for _, l := range labels {
		kb.WriteString(l.Name)
		kb.WriteByte(0)
		kb.WriteString(l.Value)
		kb.WriteByte(0)
	}
	key := kb.String()
	i, ok := c.index[key]
	if !ok {
		i = len(c.samples)
		c.index[key] = i
		c.samples = append(c.samples, &sample{labels: labels})
	}
	c.samples[i].value += by
}

// WriteText renders the exposition format.
func (r *Registry) WriteText(w io.Writer) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.counters {
		if _, err := fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", c.name, c.help, c.name); err != nil {
			return err
		}
		for _, s := range c.samples {
			parts := make([]string, len(s.labels))
			for i, l := range s.labels {
				parts[i] = l.Name + `="` + l.Value + `"`
			}
			if _, err := fmt.Fprintf(w, "%s{%s} %s\n", c.name, strings.Join(parts, ","), jsnum.Format(s.value)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Handler serves /metrics.
func (r *Registry) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_ = r.WriteText(w)
	})
	return mux
}

// Feed is the fake data source.
type Feed struct {
	Reg      *Registry
	logins   *Counter
	requests *Counter
	rng      *rand.Rand
	Interval time.Duration
}

// NewFeed registers counters.logins and counters.requests.
func NewFeed(rng *rand.Rand) *Feed {
	r := &Registry{}
	return &Feed{
		Reg:      r,
		logins:   r.NewCounter("counters", "logins", "Counters"),
		requests: r.NewCounter("counters", "requests", "Counters"),
		rng:      rng,
		Interval: 10 * time.Second,
	}
}

func lbl(server, app, geohash string) []Label {
	return []Label{{"server", server}, {"app", app}, {"geohash", geohash}}
}

// Tick is one 10 s update of every label set.
func (f *Feed) Tick() {
	const variation = 2.0
	for _, l := range [][]Label{
		lbl("backend-01", "backend", "9wvfgzurfzb"),
		lbl("backend-02", "backend", "dre33fzyxcrz"),
		lbl("webserver-01", "frontend", "dr199bpvpcru"),
		lbl("webserver-02", "frontend", "9yy21uzzxypg"),
		lbl("webserver_03", "frontend", "gc6j7crvrcpf"),
		lbl("webserver.03", "frontend", "u6g9zuxvxypv"),
	} {
		f.Reg.Add(f.logins, l, f.rng.Float64()*variation-variation/2)
		f.Reg.Add(f.requests, l, 100+f.rng.Float64()*10)
	}
}

// Serve listens on addr (":9091" in production) and ticks until ctx is cancelled.
func (f *Feed) Serve(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return f.ServeListener(ctx, ln)
}

// ServeListener is Serve on an existing listener.
func (f *Feed) ServeListener(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: f.Reg.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	go runner.Every(ctx, f.Interval, f.Tick)
	log.Printf("serving /metrics on %s, updating every %v", ln.Addr(), f.Interval)
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
