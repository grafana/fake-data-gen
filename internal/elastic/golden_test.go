package elastic

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
)

type recorded struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	Body   any    `json:"body"`
}

func loadGolden(t *testing.T, path string) []recorded {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []recorded
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r recorded
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// captureGo runs the feed against a stub until it has seen n requests.
func captureGo(t *testing.T, v Version, n int) []recorded {
	t.Helper()
	var mu sync.Mutex
	var got []recorded
	done := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body any
		if len(b) > 0 {
			if err := json.Unmarshal(b, &body); err != nil {
				t.Errorf("non-JSON body: %s", b)
			}
		}
		mu.Lock()
		got = append(got, recorded{r.Method, r.URL.Path, body})
		if len(got) >= n {
			once.Do(func() { close(done) })
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()

	// same pinned instant the Node capture used
	clk := &clock.Fixed{T: time.Date(2026, 12, 23, 13, 37, 21, 0, time.UTC)}
	feed := NewFeed(Config{BaseURL: srv.URL, Version: v, Clock: clk, Rng: rand.New(rand.NewPCG(1, 2)),
		Interval: 20 * time.Millisecond, RetryDelay: 20 * time.Millisecond, MaxLogMillis: 1e9})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() { _ = feed.Run(ctx) }()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("timeout waiting for requests")
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]recorded(nil), got[:n]...)
}

func keys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

var locationRe = regexp.MustCompile(`^-?\d+(\.\d+)?(e[+-]\d+)?, -?\d+(\.\d+)?(e[+-]\d+)?$`)

// The Go feed must send what Node sent: same request sequence, byte-equivalent templates, same document shapes. Values that
// come from the random generator (@value, @location) are checked for type/format rather than equality because Node's
// Math.random and Go's PCG produce different numbers.
func TestMatchesNodeRequests(t *testing.T) {
	for _, v := range []Version{V2, V6, V7} {
		t.Run(fmt.Sprintf("es%d", v), func(t *testing.T) {
			want := loadGolden(t, fmt.Sprintf("testdata/node_es%d.jsonl", v))
			got := captureGo(t, v, len(want))

			for i := range want {
				w, g := want[i], got[i]
				if w.Method != g.Method || w.URL != g.URL {
					t.Fatalf("request %d: go %s %s, node %s %s", i, g.Method, g.URL, w.Method, w.URL)
				}
				if i < 3 { // GET / and both template PUTs must be identical documents
					if !reflect.DeepEqual(w.Body, g.Body) {
						wb, _ := json.MarshalIndent(w.Body, "", " ")
						gb, _ := json.MarshalIndent(g.Body, "", " ")
						t.Fatalf("request %d body differs\nnode: %s\ngo:   %s", i, wb, gb)
					}
					continue
				}
				wm, gm := w.Body.(map[string]any), g.Body.(map[string]any)
				if !reflect.DeepEqual(keys(wm), keys(gm)) {
					t.Fatalf("doc %d keys: node %v, go %v", i, keys(wm), keys(gm))
				}
				for _, k := range []string{"@metric", "@timestamp", "@tags", "@source", "@hostname"} {
					if wv, ok := wm[k]; ok && !reflect.DeepEqual(wv, gm[k]) {
						t.Errorf("doc %d %s: node %v, go %v", i, k, wv, gm[k])
					}
				}
				if _, ok := gm["@value"].(float64); !ok {
					t.Errorf("doc %d @value is %T", i, gm["@value"])
				}
				if loc, ok := wm["@location"]; ok {
					if s, _ := gm["@location"].(string); !locationRe.MatchString(s) || !locationRe.MatchString(loc.(string)) {
						t.Errorf("doc %d @location %v (node %v)", i, gm["@location"], loc)
					}
				}
			}
		})
	}
}

func TestDerivativeIsLastAndGrows(t *testing.T) {
	f := NewFeed(Config{Version: V7, Clock: &clock.Fixed{T: time.Unix(0, 0).UTC()}, Rng: rand.New(rand.NewPCG(3, 4))})
	a, b := f.MetricDocs(), f.MetricDocs()
	if len(a) != 12 || a[11].Body["@metric"] != "derivative" || a[11].Body["@value"] != 100.0 || b[11].Body["@value"] != 200.0 {
		t.Fatalf("derivative docs: %+v / %+v", a[11].Body, b[11].Body)
	}
}

func TestDocTypesPerVersion(t *testing.T) {
	for v, want := range map[Version][2]string{V2: {"metric", "log"}, V6: {"metric", "log"}, V7: {"_doc", "_doc"}} {
		if v.MetricType() != want[0] || v.LogType() != want[1] {
			t.Errorf("v%d types = %s/%s", v, v.MetricType(), v.LogType())
		}
	}
}

func TestIndexSuffixIsMomentFormat(t *testing.T) {
	if got := IndexSuffix(time.Date(2026, 1, 5, 23, 59, 0, 0, time.UTC)); got != "2026.01.05" {
		t.Fatalf("got %q", got)
	}
}

func TestRandomPoint(t *testing.T) {
	// With u=0 the radius is 0: the point is the (lat, lon-corrected) centre itself.
	if got := RandomPoint(0, 10, 100, 0, 0.25); got != "0, 10" {
		t.Errorf("zero radius, got %q", got)
	}
	// Property: for any draw the latitude moves by at most the radius in degrees.
	rd := 100.0 / 111300
	rng := rand.New(rand.NewPCG(5, 6))
	for i := 0; i < 1000; i++ {
		lat, lon := rng.Float64()*50, rng.Float64()*50
		var gotLat, gotLon float64
		if _, err := fmt.Sscanf(RandomPoint(lat, lon, 100, rng.Float64(), rng.Float64()), "%g, %g", &gotLat, &gotLon); err != nil {
			t.Fatal(err)
		}
		if d := gotLat - lat; d > rd+1e-12 || d < -rd-1e-12 {
			t.Fatalf("latitude moved by %v > %v", d, rd)
		}
	}
}

func TestLogDocShape(t *testing.T) {
	f := NewFeed(Config{Version: V6, Clock: &clock.Fixed{T: time.Date(2026, 12, 23, 1, 0, 0, 0, time.UTC)}, Rng: rand.New(rand.NewPCG(1, 1))})
	d := f.LogDoc()
	if d.Index != "logs-2026.12.23" || d.Type != "log" || d.Body["@message"] != "Deployed website" {
		t.Fatalf("%+v", d)
	}
	b, _ := json.Marshal(d.Body)
	if !json.Valid(b) {
		t.Fatal("log doc must be valid JSON")
	}
}

func TestRecoveryRestartsFromTemplates(t *testing.T) {
	var mu sync.Mutex
	var puts, posts int
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			puts++
		case http.MethodPost:
			posts++
			if fail { // first metric write fails -> recovery
				fail = false
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	feed := NewFeed(Config{BaseURL: srv.URL, Version: V7, Rng: rand.New(rand.NewPCG(1, 2)), Interval: 15 * time.Millisecond, RetryDelay: 15 * time.Millisecond, MaxLogMillis: 1e9})
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	_ = feed.Run(ctx)
	mu.Lock()
	defer mu.Unlock()
	if puts < 4 || posts < 13 { // templates installed at least twice, and the feed kept writing afterwards
		t.Fatalf("puts=%d posts=%d", puts, posts)
	}
}
