package jsnum

import (
	"math"
	"testing"
)

func TestFormat(t *testing.T) {
	// Expected values were produced by Node's String(n).
	tests := []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "0"},
		{286, "286"},
		{-286, "-286"},
		{5.05, "5.05"},
		{sum(0.1, 0.2), "0.30000000000000004"},
		{100, "100"},
		{1e21, "1e+21"},
		{1e20, "100000000000000000000"},
		{123456789012345680000, "123456789012345680000"},
		{1.5e-7, "1.5e-7"},
		{1e-6, "0.000001"},
		{0.000001234, "0.000001234"},
		{1.2345e-7, "1.2345e-7"},
		{1.7976931348623157e308, "1.7976931348623157e+308"},
		{5e-324, "5e-324"},
		{math.NaN(), "NaN"},
		{math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"},
		{3.3333333333333335, "3.3333333333333335"},
		{1.0 / 6, "0.16666666666666666"},
	}
	for _, tt := range tests {
		if got := Format(tt.in); got != tt.want {
			t.Errorf("Format(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// sum avoids Go constant folding, which would compute 0.1+0.2 exactly.
func sum(a, b float64) float64 { return a + b }
