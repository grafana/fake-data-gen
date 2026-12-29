// Package elastic ports the Elasticsearch 2.x, 6.x and 7.x live feeds (three near-identical Node files).
package elastic

// Version selects the Elasticsearch flavour.
type Version int

// Supported versions.
const (
	V2 Version = 2
	V6 Version = 6
	V7 Version = 7
)

// MetricType is the document type used when posting to metrics-* indices.
func (v Version) MetricType() string {
	if v == V7 {
		return "_doc"
	}
	return "metric"
}

// LogType is the document type used when posting to logs-* indices. (Under V2 the template maps "logs" but documents are
// posted as "log", exactly like Node.)
func (v Version) LogType() string {
	if v == V7 {
		return "_doc"
	}
	return "log"
}

type m = map[string]any

func settings() m { return m{"number_of_shards": 1, "number_of_replicas": 0} }

func metricProps() m {
	return m{
		"@value":     m{"type": "float"},
		"@timestamp": m{"type": "date", "format": "epoch_millis"},
		"@location":  m{"type": "geo_point"},
	}
}

func dynamicStrings(v Version) []any {
	mapping := m{"type": "keyword"}
	if v == V2 {
		mapping = m{"type": "string", "index": "not_analyzed", "omit_norms": true}
	}
	return []any{m{"strings": m{"match_mapping_type": "string", "mapping": mapping}}}
}

// MetricsTemplate is the body PUT to /_template/metrics.
func MetricsTemplate(v Version) map[string]any {
	body := m{"_source": m{"enabled": v == V7}, "properties": metricProps(), "dynamic_templates": dynamicStrings(v)}
	switch v {
	case V7:
		// no mapping type level
		return m{"template": "metrics-*", "settings": settings(), "mappings": body}
	case V2:
		body["_all"] = m{"enabled": false}
	}
	return m{"template": "metrics-*", "settings": settings(), "mappings": m{"metric": body}}
}

// LogsTemplate is the body PUT to /_template/logs.
func LogsTemplate(v Version) map[string]any {
	body := m{"_source": m{"enabled": true}, "properties": m{"@timestamp": m{"type": "date", "format": "epoch_millis"}}}
	switch v {
	case V7:
		return m{"template": "logs-*", "settings": settings(), "mappings": body}
	case V2:
		return m{"template": "logs-*", "settings": settings(), "mappings": m{"logs": body}}
	}
	return m{"template": "logs-*", "settings": settings(), "mappings": m{"log": body}}
}
