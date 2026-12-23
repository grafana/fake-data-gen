package graphite

import (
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

// Import replays every series backwards from now for the given number of days, bouncing between the ends of the
// recorded data, at the resolution the retention schema would store each age at.
func Import(emit Emitter, files []dataset.File, version string, days float64, clk clock.Clock) {
	for _, f := range files {
		for _, s := range f.Data {
			importSeries(emit, f, s, version, days, clk)
		}
	}
}

func importSeries(emit Emitter, meta dataset.File, series dataset.Series, version string, days float64, clk clock.Clock) {
	key := Key(meta.Pattern, series.Target, version)
	pts := series.Datapoints
	n := len(pts)
	if n == 0 {
		return
	}

	index := FindCurrentIndex(pts, clk.Now())
	currentDate := clk.Now()
	direction := -1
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
		if float64(loops) >= days {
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
				step(spp)
			}
		}
	}
}
