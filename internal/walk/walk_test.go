package walk

import (
	"math"
	"math/rand/v2"
	"testing"
)

func newTestWalker(seed uint64) *Walker {
	return New(rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)))
}

func TestStepDeterministicWithSeed(t *testing.T) {
	a, b := newTestWalker(1), newTestWalker(1)
	for i := 0; i < 100; i++ {
		if x, y := a.Step("m", 100, 2), b.Step("m", 100, 2); x != y {
			t.Fatalf("step %d differs: %v vs %v", i, x, y)
		}
	}
}

func TestStepStartsAtStart(t *testing.T) {
	w := newTestWalker(7)
	v := w.Step("m", 100, 2)
	if math.Abs(v-100) > 1 {
		t.Fatalf("first step %v should be within variation/2 of start", v)
	}
}

// Each increment must lie in [-variation/2, +variation/2), be centred on zero and spread roughly uniformly.
func TestStepIncrementDistribution(t *testing.T) {
	const (
		n         = 200000
		variation = 20.0
		buckets   = 10
	)
	w := newTestWalker(42)
	prev := w.Step("m", 1e6, variation) // large start so we never hit the exactly-zero reseed
	var sum, sumSq float64
	hist := make([]int, buckets)
	for i := 0; i < n; i++ {
		cur := w.Step("m", 1e6, variation)
		d := cur - prev
		prev = cur
		if d < -variation/2-1e-6 || d >= variation/2+1e-6 {
			t.Fatalf("increment %v outside [-%v, %v)", d, variation/2, variation/2)
		}
		sum += d
		sumSq += d * d
		b := int((d + variation/2) / variation * buckets)
		if b >= buckets {
			b = buckets - 1
		}
		hist[b]++
	}
	mean := sum / n
	variance := sumSq/n - mean*mean
	wantVar := variation * variation / 12 // uniform variance
	if math.Abs(mean) > 0.1 {
		t.Errorf("mean increment %v not close to 0", mean)
	}
	if math.Abs(variance-wantVar)/wantVar > 0.02 {
		t.Errorf("variance %v, want about %v", variance, wantVar)
	}
	for i, c := range hist {
		if got := float64(c) / n; math.Abs(got-1.0/buckets) > 0.01 {
			t.Errorf("bucket %d has share %v, want about %v", i, got, 1.0/buckets)
		}
	}
}

func TestStateIsSharedByName(t *testing.T) {
	w := newTestWalker(3)
	w.Step("logins.count", 100, 2)
	w.Step("logins.count", 100, 2) // same name, different tags in the writers: must advance the same value
	other := w.Step("cpu", 100, 2)
	if math.Abs(other-100) > 1 {
		t.Fatalf("independent name should start fresh near 100, got %v", other)
	}
	if w.Value("logins.count") == w.Value("cpu") {
		t.Fatal("different names must not share state")
	}
}

func TestZeroValueIsReseeded(t *testing.T) {
	w := newTestWalker(5)
	w.data["m"] = 0
	if v := w.Step("m", 500, 2); math.Abs(v-500) > 1 {
		t.Fatalf("zero state should reseed to start, got %v", v)
	}
}
