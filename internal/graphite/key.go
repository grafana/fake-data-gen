// Package graphite ports the graphite import and live feeds from the Node app.
package graphite

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/grafana/fake-data-gen/internal/jsnum"
)

// Line is one carbon plaintext sample.
type Line struct {
	Key   string
	Value float64
	Ts    int64 // unix seconds
}

// String renders the carbon plaintext protocol form "key value timestamp".
func (l Line) String() string {
	return l.Key + " " + jsnum.Format(l.Value) + " " + strconv.FormatInt(l.Ts, 10)
}

// Emitter receives samples.
type Emitter func(Line)

var targetTmpl = regexp.MustCompile(`<%=\s*target\s*%>`)

func substitute(pattern, target string) string {
	return targetTmpl.ReplaceAllLiteralString(pattern, target)
}

// Key builds the metric path for a series.
//
// For graphite 1.1 the pattern is converted to the tagged format: the pattern is rendered with an empty
// target, the first ".." collapsed to ".", and ";target=<target>" appended. Otherwise the target is
// substituted into the pattern.
//
// NOTE: the Node code called lodash 3's _.template(pattern, data). After the dependency moved to
// lodash 4 that call returned a function instead of a string, so the shipped image sent the function source as the
// metric name. This port implements the intended (lodash 3) behaviour.
func Key(pattern, target, version string) string {
	if version == "1.1" {
		key := strings.Replace(substitute(pattern, ""), "..", ".", 1)
		return key + ";target=" + target
	}
	return substitute(pattern, target)
}

// setYear, setMonth and setDay mimic JavaScript's Date#setFullYear/setMonth/setDate: the other fields are
// kept and out-of-range results roll over (Feb 29 -> Mar 1, Apr 31 -> May 1).
func setYear(t time.Time, y int) time.Time {
	return time.Date(y, t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

func setMonth(t time.Time, m time.Month) time.Time {
	return time.Date(t.Year(), m, t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

func setDay(t time.Time, d int) time.Time {
	return time.Date(t.Year(), t.Month(), d, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// ServerName formats "server_001" style names (zero-padded to 3 digits).
func serverName(i int) string {
	s := strconv.Itoa(i)
	return "server_" + "000"[:max(0, 3-len(s))] + s
}

// randomWalkServer formats the "000".."002" suffix used by the tagged random-walk series.
func paddedIndex(i int) string {
	s := strconv.Itoa(i)
	return "000"[:max(0, 3-len(s))] + s
}
