// Package influx writes the fake InfluxDB 1.x data set over the HTTP line protocol.
package influx

import (
	"sort"
	"strconv"
	"strings"
)

// Point is one measurement sample. Field values are float64 or string.
type Point struct {
	Measurement string
	Tags        map[string]string
	Fields      []Field
}

// Field is one field key/value; V is float64 or string.
type Field struct {
	Key string
	V   any
}

var (
	measurementEscaper = strings.NewReplacer(",", `\,`, " ", `\ `)
	keyEscaper         = strings.NewReplacer(",", `\,`, "=", `\=`, " ", `\ `)
	stringEscaper      = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

// Encode renders the point in line protocol (no timestamp, the server assigns it). Tags are sorted by key,
// as recommended for write performance and as the Node client did.
func (p Point) Encode() string {
	var b strings.Builder
	b.WriteString(measurementEscaper.Replace(p.Measurement))

	keys := make([]string, 0, len(p.Tags))
	for k := range p.Tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteByte(',')
		b.WriteString(keyEscaper.Replace(k))
		b.WriteByte('=')
		b.WriteString(keyEscaper.Replace(p.Tags[k]))
	}

	b.WriteByte(' ')
	for i, f := range p.Fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(keyEscaper.Replace(f.Key))
		b.WriteByte('=')
		switch v := f.V.(type) {
		case float64:
			b.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
		case string:
			b.WriteByte('"')
			b.WriteString(stringEscaper.Replace(v))
			b.WriteByte('"')
		default:
			panic("influx: unsupported field type")
		}
	}
	return b.String()
}

// EncodeAll joins points with newlines.
func EncodeAll(ps []Point) string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Encode()
	}
	return strings.Join(lines, "\n")
}
