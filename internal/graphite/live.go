package graphite

import (
	"context"
	"math"
	"math/rand/v2"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/dataset"
)

type livePoint struct {
	v    float64
	null bool
}

type liveMetric struct {
	key        string
	points     []livePoint
	index      int
	secPerPt   float64
	direction  int
	randomWalk bool
	last       time.Time
	hasLast    bool
}

// Live feeds recorded series forward in time, plus synthetic random-walk series.
type Live struct {
	metrics []*liveMetric
	rng     *rand.Rand
	emit    Emitter
	clk     clock.Clock
}

// NewLive builds the live feed: every recorded series (starting at the point closest to the current time of
// day), 12 random-walk server series and 45 tagged random-walk series.
func NewLive(files []dataset.File, version string, clk clock.Clock, rng *rand.Rand, emit Emitter) *Live {
	l := &Live{rng: rng, emit: emit, clk: clk}
	byKey := map[string]int{}

	// add registers a metric, replacing an earlier one with the same key but keeping its position
	// (the same behaviour as assigning to an existing JS object property).
	add := func(m *liveMetric) {
		if i, ok := byKey[m.key]; ok {
			l.metrics[i] = m
			return
		}
		byKey[m.key] = len(l.metrics)
		l.metrics = append(l.metrics, m)
	}

	now := clk.Now()
	for _, f := range files {
		for _, s := range f.Data {
			pts := make([]livePoint, len(s.Datapoints))
			for i, p := range s.Datapoints {
				if p.Value == nil {
					pts[i] = livePoint{null: true}
				} else {
					pts[i] = livePoint{v: *p.Value}
				}
			}
			add(&liveMetric{
				key:       Key(f.Pattern, s.Target, version),
				points:    pts,
				index:     FindCurrentIndex(s.Datapoints, now),
				secPerPt:  float64(f.SecondsPerPoint),
				direction: 1,
			})
		}
	}

	walker := func(key string) *liveMetric {
		return &liveMetric{key: key, points: []livePoint{{v: 1000}}, secPerPt: 10, randomWalk: true}
	}

	const serversCount = 4
	for _, dc := range []string{"dc=eu", "dc=us", "dc=asia"} {
		for i := 1; i <= serversCount; i++ {
			server := serverName(i)
			if version == "1.1" {
				add(walker("servers.requests.count;" + dc + ";server=" + server))
			} else {
				add(walker("servers." + dc[3:] + "." + server + ".requests.count"))
			}
		}
	}

	// lots of tagged series
	for _, dc := range []string{"us-east-1", "us-west-1", "us-west-2", "asia-1", "eu-west-1"} {
		for _, app := range []string{"notifications", "logger", "collector"} {
			for i := 0; i < 3; i++ {
				add(walker("random-walk.count;dc=" + dc + ";app=" + app + ";server=" + paddedIndex(i)))
			}
		}
	}
	return l
}

// Len returns the number of series in the feed.
func (l *Live) Len() int { return len(l.metrics) }

// Tick performs one pass (the Node app ran it once per second). Random-walk series move on every tick; a value is
// only sent once the series' secondsPerPoint has elapsed since it last sent, and only when it is non-zero.
func (l *Live) Tick() {
	now := l.clk.Now()
	for _, m := range l.metrics {
		cur := &m.points[m.index]

		if m.randomWalk {
			cur.v += l.rng.Float64()*100 - 100/2
		}

		// check if it is time to send next value
		if m.hasLast && now.Sub(m.last).Seconds() < m.secPerPt {
			continue
		}

		if !cur.null && cur.v != 0 && !math.IsNaN(cur.v) {
			l.emit(Line{m.key, cur.v, now.Unix()})
		}

		m.last = now
		m.hasLast = true
		m.index += m.direction
		if m.index == -1 || m.index == len(m.points) {
			m.direction = -m.direction
			m.index += m.direction
		}
	}
}

// Run ticks every second until ctx is cancelled; flush is called after each tick.
func (l *Live) Run(ctx context.Context, flush func()) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.Tick()
			if flush != nil {
				flush()
			}
		}
	}
}
