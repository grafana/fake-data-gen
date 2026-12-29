// Package walk implements the random walk used by every live writer.
package walk

import "math/rand/v2"

// Walker keeps one running value per metric name.
//
// The Node implementation keyed its state by metric name only (not name+tags), so every series that
// shares a name advances the same value. That is preserved on purpose: it is what the dashboards
// built on this data were designed against.
type Walker struct {
	rng  *rand.Rand
	data map[string]float64
}

// New returns a Walker drawing from rng.
func New(rng *rand.Rand) *Walker {
	return &Walker{rng: rng, data: map[string]float64{}}
}

// Step advances the walk for name and returns the new value:
//
//	v = start (if unset or exactly 0); v += rand*variation - variation/2
func (w *Walker) Step(name string, start, variation float64) float64 {
	// Node used `if (!data[name])`, so a value of exactly 0 is re-seeded too.
	if w.data[name] == 0 {
		w.data[name] = start
	}
	w.data[name] += w.rng.Float64()*variation - variation/2
	return w.data[name]
}

// Value returns the current value for name without advancing it.
func (w *Walker) Value(name string) float64 { return w.data[name] }
