// Package jsnum formats float64 values exactly like JavaScript's Number.prototype.toString().
//
// The Node implementation interpolated numbers into plaintext protocols via JS string conversion, so
// byte-for-byte compatible output needs the same shortest-round-trip digits and the same switch to
// exponent notation (below 1e-6 and from 1e21 up).
package jsnum

import (
	"math"
	"strconv"
	"strings"
)

// Format returns the JavaScript string form of v.
func Format(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Infinity"
	case math.IsInf(v, -1):
		return "-Infinity"
	case v == 0:
		return "0" // also covers -0
	}

	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}

	// 'e' with -1 precision yields the shortest digits that round-trip: d.ddde±XX
	e := strconv.FormatFloat(v, 'e', -1, 64)
	mant, expStr, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expStr)
	digits := strings.Replace(mant, ".", "", 1)
	k := len(digits)
	n := exp + 1 // position of the decimal point relative to the digit string

	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	}

	expPart := n - 1
	expSign := "+"
	if expPart < 0 {
		expSign = "-"
		expPart = -expPart
	}
	if k == 1 {
		return sign + digits + "e" + expSign + strconv.Itoa(expPart)
	}
	return sign + digits[:1] + "." + digits[1:] + "e" + expSign + strconv.Itoa(expPart)
}
