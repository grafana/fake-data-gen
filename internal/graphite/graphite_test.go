package graphite

import (
	"bufio"
	"context"
	"math"
	"math/rand/v2"
	"net"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/dataset"
)

func pt(v float64, ts int64) dataset.Point { return dataset.Point{Value: &v, Ts: ts} }
func nullPt(ts int64) dataset.Point        { return dataset.Point{Ts: ts} }

func utc(y int, m time.Month, d, h, mi, s int) time.Time {
	return time.Date(y, m, d, h, mi, s, 0, time.UTC)
}

func TestKey(t *testing.T) {
	tests := []struct {
		name, pattern, target, version, want string
	}{
		{"plain 0.9", "apps.fakesite.<%= target %>.counters.requests.count", "web_server_01", "0.9", "apps.fakesite.web_server_01.counters.requests.count"},
		{"empty version is plain", "a.<%= target %>.b", "x", "", "a.x.b"},
		{"whitespace variants", "a.<%=target%>.<%=   target   %>", "x", "0.9", "a.x.x"},
		{"1.1 converts to tagged", "apps.fakesite.<%= target %>.counters.requests.count", "web_server_01", "1.1", "apps.fakesite.counters.requests.count;target=web_server_01"},
		{"1.1 collapses only the first ..", "a.<%= target %>.b.<%= target %>.c", "x", "1.1", "a.b..c;target=x"},
		{"1.1 on already tagged pattern keeps tags", "requests.count;server=<%= target %>;env=production", "web", "1.1", "requests.count;server=;env=production;target=web"},
		{"target with regexp metacharacters is literal", "a.<%= target %>", "$1.\\x", "0.9", "a.$1.\\x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Key(tt.pattern, tt.target, tt.version); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLineString(t *testing.T) {
	if got, want := (Line{"a.b", 5.05, 1700000000}).String(), "a.b 5.05 1700000000"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
	if got, want := (Line{"a.b", 1e21, 1}).String(), "a.b 1e+21 1"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestServerAndPaddedNames(t *testing.T) {
	for i, want := range map[int]string{1: "server_001", 4: "server_004", 12: "server_012", 123: "server_123", 1234: "server_1234"} {
		if got := serverName(i); got != want {
			t.Errorf("serverName(%d) = %q, want %q", i, got, want)
		}
	}
	for i, want := range map[int]string{0: "000", 2: "002", 10: "010"} {
		if got := paddedIndex(i); got != want {
			t.Errorf("paddedIndex(%d) = %q, want %q", i, got, want)
		}
	}
}

func TestSetDateHelpersMatchJSOverflow(t *testing.T) {
	// JS: new Date(2024-02-29).setFullYear(2025) -> 2025-03-01
	if got, want := setYear(utc(2024, 2, 29, 10, 0, 0), 2025), utc(2025, 3, 1, 10, 0, 0); !got.Equal(want) {
		t.Errorf("setYear = %v want %v", got, want)
	}
	// JS: new Date(2024-01-31).setMonth(1) -> 2024-03-02 (Feb 31 rolls over, 2024 is a leap year)
	if got, want := setMonth(utc(2024, 1, 31, 0, 0, 0), time.February), utc(2024, 3, 2, 0, 0, 0); !got.Equal(want) {
		t.Errorf("setMonth = %v want %v", got, want)
	}
	if got, want := setDay(utc(2024, 4, 10, 5, 6, 7), 31), utc(2024, 5, 1, 5, 6, 7); !got.Equal(want) {
		t.Errorf("setDay = %v want %v", got, want)
	}
}

func TestFindCurrentIndex(t *testing.T) {
	// One point every 6 hours starting at 00:00 on an arbitrary old day.
	base := utc(2014, 5, 1, 0, 0, 0).Unix()
	points := []dataset.Point{pt(1, base), pt(2, base+6*3600), pt(3, base+12*3600), pt(4, base+18*3600), pt(5, base+24*3600)}

	tests := []struct {
		name string
		now  time.Time
		want int
	}{
		{"just after midnight", utc(2026, 12, 23, 0, 30, 0), 0},
		{"closest to 06:00", utc(2026, 12, 23, 5, 0, 0), 1},
		{"exactly 12:00", utc(2026, 12, 23, 12, 0, 0), 2},
		{"late evening picks 18:00", utc(2026, 12, 23, 20, 0, 0), 3},
		// the 5th point is 24h after the first, so it lands on today's 00:00 again; the scan has already stopped at 18:00
		{"just before midnight stops at the 18:00 point", utc(2026, 12, 23, 23, 59, 0), 3},
		{"tie between two points resolves to the later one", utc(2026, 12, 23, 3, 0, 0), 1},
		{"leap day not in target year still resolves", utc(2025, 3, 1, 12, 0, 0), 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FindCurrentIndex(points, tt.now); got != tt.want {
				t.Errorf("got %d, want %d", got, tt.want)
			}
		})
	}

	if got := FindCurrentIndex(nil, utc(2026, 1, 1, 0, 0, 0)); got != 0 {
		t.Errorf("empty slice should give 0, got %d", got)
	}
	if got := FindCurrentIndex(points[:1], utc(2026, 1, 1, 13, 0, 0)); got != 0 {
		t.Errorf("single point should give 0, got %d", got)
	}
}

func TestResolutionBoundaries(t *testing.T) {
	now := utc(2026, 12, 23, 12, 0, 0)
	ret := []int{10, 60, 600}
	tests := []struct {
		age  time.Duration
		want int
	}{
		{0, 10},
		{24 * time.Hour, 10},                    // exactly 24h is still the finest bucket
		{24*time.Hour + time.Millisecond, 60},   // just past
		{168 * time.Hour, 60},                   // exactly 7d
		{168*time.Hour + time.Millisecond, 600}, // just past
		{-2 * time.Hour, 10},                    // future dates use the absolute distance
		{-(200 * time.Hour), 600},
	}
	for _, tt := range tests {
		if got := Resolution(ret, now, now.Add(-tt.age)); got != tt.want {
			t.Errorf("age %v: got %d want %d", tt.age, got, tt.want)
		}
	}
}

// importPasses is the Node version's stopping rule (n bounces off the ends of the recording). It makes the tiny
// fixtures below small and is what the byte-for-byte Node golden is compared against.
func importPasses(emit Emitter, files []dataset.File, version string, passes int, clk clock.Clock) {
	importWith(emit, files, version, clk, func(loops int, _ time.Duration) bool { return loops >= passes })
}

type collector struct{ lines []Line }

func (c *collector) emit(l Line) { c.lines = append(c.lines, l) }

func fileWith(spp int, agg string, retention []int, s ...dataset.Series) dataset.File {
	return dataset.File{Name: "t.json", Pattern: "m.<%= target %>", Retention: retention, SecondsPerPoint: spp, Aggregation: agg, Data: s}
}

// day-aligned clock so FindCurrentIndex(now) starts at a known point.
func importClock() *clock.Fixed { return &clock.Fixed{T: utc(2026, 12, 23, 0, 0, 0)} }

func TestImportEqualResolutionBouncesAndCountsLoops(t *testing.T) {
	now := importClock().T
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	s := dataset.Series{Target: "a", Datapoints: []dataset.Point{pt(1, base), pt(2, base+10), pt(3, base+20)}}
	f := fileWith(10, "sum", []int{10, 60, 600}, s)

	var c collector
	importPasses(c.emit, []dataset.File{f}, "0.9", 2, importClock())

	// Start index 0 with direction -1: point 0 is written, the index leaves the data (-1), the loop bounces
	// (loop 1, direction +1) and walks 0,1,2 again, then bounces at the far end (loop 2) and stops.
	var values []float64
	for _, l := range c.lines {
		values = append(values, l.Value)
	}
	if want := []float64{1, 1, 2, 3}; !reflect.DeepEqual(values, want) {
		t.Fatalf("values = %v, want %v", values, want)
	}
	// timestamps walk backwards in time from now at 10 s each
	for i, l := range c.lines {
		if want := now.Unix() - int64(10*i); l.Ts != want {
			t.Errorf("line %d ts = %d, want %d", i, l.Ts, want)
		}
		if l.Key != "m.a" {
			t.Errorf("line %d key = %q", i, l.Key)
		}
	}
}

func TestImportSkipsNullsButStillAdvancesTime(t *testing.T) {
	now := importClock().T
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	s := dataset.Series{Target: "a", Datapoints: []dataset.Point{pt(1, base), nullPt(base + 10), pt(3, base+20)}}
	var c collector
	importPasses(c.emit, []dataset.File{fileWith(10, "sum", []int{10, 60, 600}, s)}, "0.9", 2, importClock())

	// 1@now, bounce, 1@now-10, null consumes now-20, 3@now-30
	if len(c.lines) != 3 || c.lines[0].Value != 1 || c.lines[1].Value != 1 || c.lines[2].Value != 3 {
		t.Fatalf("lines = %+v", c.lines)
	}
	if c.lines[2].Ts != now.Unix()-30 {
		t.Errorf("null point must consume its time slot: ts = %d, want %d", c.lines[2].Ts, now.Unix()-30)
	}
}

func TestImportAggregation(t *testing.T) {
	// data recorded every 10s but old data is stored at 60s resolution -> 6 points per output.
	// Use retention [60,60,60] so everything is aggregated, factor = 6.
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	var pts []dataset.Point
	for i := 0; i < 12; i++ {
		pts = append(pts, pt(float64(i+1), base+int64(10*i)))
	}
	for _, tt := range []struct {
		agg  string
		want []float64
	}{
		// Windows of 6 points. The first one starts by stepping off the front (index -1), bounces and re-reads
		// point 1, and the last one bounces off the end and re-reads 12, 12 ... exactly like the Node loop.
		{"sum", []float64{1 + 1 + 2 + 3 + 4 + 5, 6 + 7 + 8 + 9 + 10 + 11, 12 + 12 + 11 + 10 + 9 + 8}},
		{"avg", []float64{16.0 / 6, 51.0 / 6, 62.0 / 6}},
	} {
		t.Run(tt.agg, func(t *testing.T) {
			var c collector
			// days 1: start index 0, direction -1 -> immediate bounce (loop 1) so we need days=2 to read forward once.
			importPasses(c.emit, []dataset.File{fileWith(10, tt.agg, []int{60, 60, 60}, dataset.Series{Target: "a", Datapoints: pts})}, "0.9", 2, importClock())
			var got []float64
			for _, l := range c.lines {
				got = append(got, l.Value)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v want %v", got, tt.want)
			}
			for i := range got {
				if math.Abs(got[i]-tt.want[i]) > 1e-12 {
					t.Fatalf("got %v want %v", got, tt.want)
				}
			}
			if d := c.lines[0].Ts - c.lines[1].Ts; d != 60 {
				t.Errorf("aggregated points should be 60s apart, got %d", d)
			}
		})
	}
}

func TestImportAggregationIgnoresNullsAndEmitsNothingForAllNull(t *testing.T) {
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	pts := []dataset.Point{pt(2, base), nullPt(base + 10), pt(4, base+20), nullPt(base + 30), nullPt(base + 40), nullPt(base + 50)}
	var c collector
	importPasses(c.emit, []dataset.File{fileWith(10, "avg", []int{60, 60, 60}, dataset.Series{Target: "a", Datapoints: pts})}, "0.9", 2, importClock())
	// The first window reads 2 (twice, because of the bounce), null, 4, null, null and averages over the factor (6),
	// not over the non-null count, exactly as the Node code did. The second window is all null and writes nothing.
	if len(c.lines) != 1 || math.Abs(c.lines[0].Value-8.0/6) > 1e-12 {
		t.Fatalf("lines = %+v", c.lines)
	}
}

func TestImportUpsample(t *testing.T) {
	// recorded every 60s but retention says 10s -> each value is split in 6 and 6 lines are written, 10s apart.
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	pts := []dataset.Point{pt(60, base), pt(120, base+60)}
	var c collector
	importPasses(c.emit, []dataset.File{fileWith(60, "sum", []int{10, 10, 10}, dataset.Series{Target: "a", Datapoints: pts})}, "0.9", 2, importClock())
	// point 0 twice (bounce at the start), then point 1, 6 lines each
	if len(c.lines) != 18 {
		t.Fatalf("expected 18 lines, got %d", len(c.lines))
	}
	for i, l := range c.lines {
		want := 10.0
		if i >= 12 {
			want = 20
		}
		if l.Value != want {
			t.Errorf("line %d value %v want %v", i, l.Value, want)
		}
	}
}

func TestImportDaysZeroAndEmptySeries(t *testing.T) {
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	var c collector
	f := fileWith(10, "sum", []int{10, 60, 600}, dataset.Series{Target: "a", Datapoints: []dataset.Point{pt(1, base)}}, dataset.Series{Target: "empty"})
	importPasses(c.emit, []dataset.File{f}, "0.9", 0, importClock())
	if len(c.lines) != 0 {
		t.Fatalf("0 days must write nothing, got %v", c.lines)
	}
	importPasses(c.emit, []dataset.File{f}, "0.9", 3, importClock()) // must terminate, including the empty series
	if len(c.lines) == 0 {
		t.Fatal("expected lines for the non-empty series")
	}
}

func TestImportUsesGraphite11Keys(t *testing.T) {
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	f := fileWith(10, "sum", []int{10, 60, 600}, dataset.Series{Target: "a", Datapoints: []dataset.Point{pt(1, base), pt(1, base+10)}})
	f.Pattern = "apps.<%= target %>.count"
	var c collector
	importPasses(c.emit, []dataset.File{f}, "1.1", 2, importClock())
	if c.lines[0].Key != "apps.count;target=a" {
		t.Fatalf("key = %q", c.lines[0].Key)
	}
}

func newLive(version string, files []dataset.File, clk clock.Clock, c *collector) *Live {
	return NewLive(files, version, clk, rand.New(rand.NewPCG(1, 2)), c.emit)
}

func TestLiveSeriesSet(t *testing.T) {
	var c collector
	clk := &clock.Fixed{T: utc(2026, 12, 23, 12, 0, 0)}
	l := newLive("0.9", nil, clk, &c)
	if l.Len() != 12+45 {
		t.Fatalf("len = %d, want 57", l.Len())
	}
	l.Tick()
	got := map[string]bool{}
	for _, ln := range c.lines {
		got[ln.Key] = true
	}
	for _, want := range []string{
		"servers.eu.server_001.requests.count", "servers.asia.server_004.requests.count",
		"random-walk.count;dc=us-east-1;app=notifications;server=000", "random-walk.count;dc=eu-west-1;app=collector;server=002",
	} {
		if !got[want] {
			t.Errorf("missing series %q", want)
		}
	}

	var c11 collector
	l11 := newLive("1.1", nil, clk, &c11)
	l11.Tick()
	found := false
	for _, ln := range c11.lines {
		if ln.Key == "servers.requests.count;dc=us;server=server_003" {
			found = true
		}
	}
	if !found {
		t.Error("1.1 should use tagged server series")
	}
}

func TestLiveCadenceAndRandomWalkBounds(t *testing.T) {
	var c collector
	clk := &clock.Fixed{T: utc(2026, 12, 23, 12, 0, 0)}
	l := newLive("0.9", nil, clk, &c)

	const key = "servers.eu.server_001.requests.count"
	var ticksWithSend []int
	for i := 0; i < 35; i++ {
		before := len(c.lines)
		l.Tick()
		for _, ln := range c.lines[before:] {
			if ln.Key == key {
				ticksWithSend = append(ticksWithSend, i)
			}
			if ln.Ts != clk.T.Unix() {
				t.Fatalf("live lines are stamped with the tick time")
			}
		}
		clk.Advance(time.Second)
	}
	// first tick sends, then once every 10 seconds
	if want := []int{0, 10, 20, 30}; !reflect.DeepEqual(ticksWithSend, want) {
		t.Fatalf("send ticks = %v, want %v", ticksWithSend, want)
	}
}

func TestLiveRandomWalkStepsEveryTickEvenWhenNotSent(t *testing.T) {
	var c collector
	clk := &clock.Fixed{T: utc(2026, 12, 23, 12, 0, 0)}
	l := newLive("0.9", nil, clk, &c)
	m := l.metrics[0]
	if !m.randomWalk {
		t.Fatal("expected the first synthetic series to be a random walk (no data files given)")
	}
	prev := m.points[0].v
	for i := 0; i < 50; i++ {
		l.Tick()
		clk.Advance(time.Second)
		d := m.points[0].v - prev
		prev = m.points[0].v
		if d < -50 || d >= 50 {
			t.Fatalf("step %v outside [-50, 50)", d)
		}
	}
}

func TestLiveRecordedSeriesWalkForwardAndBounce(t *testing.T) {
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	pts := []dataset.Point{pt(1, base), nullPt(base + 10), pt(3, base+20)}
	f := fileWith(10, "sum", []int{10, 60, 600}, dataset.Series{Target: "a", Datapoints: pts})
	var c collector
	clk := &clock.Fixed{T: utc(2026, 12, 23, 0, 0, 1)}
	l := newLive("0.9", []dataset.File{f}, clk, &c)

	var seen []float64
	for i := 0; i < 70; i++ {
		before := len(c.lines)
		l.Tick()
		for _, ln := range c.lines[before:] {
			if ln.Key == "m.a" {
				seen = append(seen, ln.Value)
			}
		}
		clk.Advance(time.Second)
	}
	// index 0 -> 1 (null, nothing sent) -> 2 -> bounce back to 1 (null) -> 0 -> ...; one slot per 10 s
	if want := []float64{1, 3, 3, 1, 1}; !reflect.DeepEqual(seen[:len(want)], want) {
		t.Fatalf("seen = %v, want prefix %v", seen, want)
	}
}

func TestLiveDuplicateKeyReplacesInPlace(t *testing.T) {
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	a := fileWith(10, "sum", []int{10, 60, 600}, dataset.Series{Target: "x", Datapoints: []dataset.Point{pt(1, base)}})
	b := fileWith(10, "sum", []int{10, 60, 600}, dataset.Series{Target: "x", Datapoints: []dataset.Point{pt(2, base)}})
	var c collector
	l := newLive("0.9", []dataset.File{a, b}, &clock.Fixed{T: utc(2026, 1, 1, 0, 0, 0)}, &c)
	if l.Len() != 1+57 {
		t.Fatalf("duplicate keys should collapse, len = %d", l.Len())
	}
	l.Tick()
	if c.lines[0].Key != "m.x" || c.lines[0].Value != 2 {
		t.Fatalf("later definition should win in the original position: %+v", c.lines[0])
	}
}

func TestSinkWritesPlaintext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan []string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var lines []string
		sc := bufio.NewScanner(c)
		for sc.Scan() {
			lines = append(lines, sc.Text())
		}
		got <- lines
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s := NewSink(ctx, ln.Addr().String())
	if err := s.WaitReady(); err != nil {
		t.Fatal(err)
	}
	s.Emit(Line{"a.b", 1.5, 100})
	s.Emit(Line{"c;t=1", 2, 101})
	s.Close()

	select {
	case lines := <-got:
		if want := []string{"a.b 1.5 100", "c;t=1 2 101"}; !reflect.DeepEqual(lines, want) {
			t.Fatalf("got %q want %q", lines, want)
		}
	case <-ctx.Done():
		t.Fatal("timeout waiting for lines")
	}
}

func TestSinkWaitReadyRetriesUntilListening(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close() // nothing listening yet

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := NewSink(ctx, addr)
	done := make(chan error, 1)
	go func() { done <- s.WaitReady() }()

	time.Sleep(1500 * time.Millisecond)
	ln2, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("could not re-listen on %s: %v", addr, err)
	}
	defer ln2.Close()
	if err := <-done; err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	s.Close()
	_ = strings.TrimSpace
}

// Regression test for the --days bug: Node counted passes over the recording (--days 3 = 3 passes of a 6 h recording
// = about 12 h). The import must reach back `days` days regardless of how short the recording is.
func TestImportReachesBackRequestedDays(t *testing.T) {
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	var pts []dataset.Point
	for i := 0; i < 6; i++ { // a one-minute recording
		pts = append(pts, pt(float64(i), base+int64(10*i)))
	}
	f := fileWith(10, "sum", []int{10, 10, 10}, dataset.Series{Target: "a", Datapoints: pts})
	for _, days := range []float64{0.01, 0.5, 1} {
		var c collector
		_ = Import(context.Background(), c.emit, []dataset.File{f}, "0.9", days, importClock())
		now := importClock().T.Unix()
		oldest := c.lines[len(c.lines)-1].Ts
		want := now - int64(days*86400)
		// the last written point is the last one before the horizon: within one step of it
		if oldest > want+10 || oldest < want-10 {
			t.Errorf("days=%v: oldest ts is %d s back, want about %d", days, now-oldest, int64(days*86400))
		}
		if n := int(days * 86400 / 10); len(c.lines) < n || len(c.lines) > n+1 {
			t.Errorf("days=%v: %d lines, want about %d", days, len(c.lines), n)
		}
	}
}

func TestImportAllNullAggregationTerminates(t *testing.T) {
	base := utc(2014, 1, 1, 0, 0, 0).Unix()
	pts := []dataset.Point{nullPt(base), nullPt(base + 10), nullPt(base + 20)}
	var c collector
	_ = Import(context.Background(), c.emit, []dataset.File{fileWith(10, "avg", []int{60, 60, 60}, dataset.Series{Target: "a", Datapoints: pts})}, "0.9", 0.01, importClock())
	if len(c.lines) != 0 {
		t.Fatalf("all-null series must write nothing, got %d lines", len(c.lines))
	}
}
