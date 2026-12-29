package graphite

import (
	"context"
	"time"

	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/dataset"
)

// FindCurrentIndex returns the index of the datapoint whose time of day is closest to now's, after moving
// every point onto today's date. It stops at the first point that is further away than the previous one.
func FindCurrentIndex(points []dataset.Point, now time.Time) int {
	lastDiff := time.Duration(-1)
	lastIndex := 0
	for i, p := range points {
		date := time.Unix(p.Ts, 0).In(now.Location())
		date = setYear(date, now.Year())
		date = setMonth(date, now.Month())
		date = setDay(date, now.Day())

		diff := absDur(now.Sub(date))
		if lastDiff != -1 && diff > lastDiff {
			break
		}
		lastDiff = diff
		lastIndex = i
	}
	return lastIndex
}

// Resolution picks the retention bucket (seconds per point) for a timestamp relative to now:
// up to 24h old uses retention[0], up to 7 days uses retention[1], older uses retention[2].
func Resolution(retention []int, now, date time.Time) int {
	hours := absDur(now.Sub(date)).Hours()
	if hours <= 24 {
		return retention[0]
	}
	if hours <= 168 {
		return retention[1]
	}
	return retention[2]
}

// Import replays every series backwards from now until it has written `days` days of history, bouncing between
// the ends of the recorded data (the recordings cover only a few hours, so they are replayed repeatedly), at the
// resolution the retention schema would store each age at.
//
// The Node version stopped after `days` passes over the recording instead of after `days` days of timestamps,
// so --days 3 produced about 12 h of history. Here the loop ends once the written timestamps are `days` days old.
//
// It returns ctx.Err() when ctx is cancelled before the import is complete.
func Import(ctx context.Context, emit Emitter, files []dataset.File, version string, days float64, clk clock.Clock) error {
	horizon := time.Duration(days * 24 * float64(time.Hour))
	importWith(emit, files, version, clk, func(loops int, elapsed time.Duration) bool { return elapsed >= horizon || ctx.Err() != nil })
	return ctx.Err()
}

// importWith is the import loop. stop is asked before every step with the number of bounces so far and how far back
// in time the series has been written; Import stops on elapsed time, the Node-compatible test helper on bounces.
func importWith(emit Emitter, files []dataset.File, version string, clk clock.Clock, stop func(loops int, elapsed time.Duration) bool) {
	for _, f := range files {
		for _, s := range f.Data {
			importSeries(emit, f, s, version, clk, stop)
		}
	}
}

func importSeries(emit Emitter, meta dataset.File, series dataset.Series, version string, clk clock.Clock, stop func(int, time.Duration) bool) {
	key := Key(meta.Pattern, series.Target, version)
	pts := series.Datapoints
	n := len(pts)
	if n == 0 {
		return
	}

	index := FindCurrentIndex(pts, clk.Now())
	currentDate := clk.Now()
	direction := -1
	start := clk.Now()
	loops := 0
	metaSpp := float64(meta.SecondsPerPoint)

	// bounce reverses direction when index leaves the data, counting one loop.
	bounce := func() {
		if index == -1 || index == n {
			direction = -direction
			index += direction
			loops++
		}
	}
	step := func(spp int) { currentDate = currentDate.Add(-time.Duration(spp) * time.Second) }

	for {
		bounce()
		if stop(loops, start.Sub(currentDate)) {
			return
		}

		spp := Resolution(meta.Retention, clk.Now(), currentDate)

		// ignore null values
		if pts[index].Value == nil {
			index += direction
			step(spp)
			continue
		}

		switch sppF := float64(spp); {
		case sppF < metaSpp:
			// need more points than recorded: spread each recorded value over factor points
			factor := metaSpp / sppF
			for i := 0; float64(i) < factor; i++ {
				emit(Line{key, *pts[index].Value / factor, currentDate.Unix()})
				step(spp)
			}
			index += direction

		case sppF == metaSpp:
			emit(Line{key, *pts[index].Value, currentDate.Unix()})
			step(spp)
			index += direction

		default:
			// need to aggregate points
			factor := sppF / metaSpp
			var value float64
			have := false
			for i := 0; float64(i) < factor; i++ {
				if v := pts[index].Value; v != nil {
					value += *v
					have = true
				}
				index += direction
				bounce()
			}
			if have {
				if meta.Aggregation == "avg" {
					value /= factor
				}
				emit(Line{key, value, currentDate.Unix()})
			}
			step(spp) // also when the whole window was null, so an all-null series still terminates
		}
	}
}
