package main

import (
	"strings"
	"testing"

	"github.com/grafana/fake-data-gen/internal/config"
)

func TestKairosDBIsRejected(t *testing.T) {
	_, err := buildJobs(config.Options{KairosDB: true})
	if err == nil || !strings.Contains(err.Error(), "never worked") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildJobsSelection(t *testing.T) {
	o := config.Options{Server: "h", Graphite: true, Live: true, Prom: true, InfluxDB: true, InfluxDB08: true, Elasticsearch: true,
		Elasticsearch6: true, Elasticsearch7: true, OpenTSDB: true, GrafanaLive: true, MySQL: true, Postgres: true, MSSQL: true, Vertica: true}
	jobs, err := buildJobs(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 13 {
		t.Fatalf("got %d jobs", len(jobs))
	}
	if jobs, _ := buildJobs(config.Options{Graphite: true}); len(jobs) != 0 {
		t.Fatal("--graphite without --live/--import has nothing to do")
	}
	if _, err := buildJobs(config.Options{NewRelic: true}); err == nil {
		t.Fatal("newrelic without credentials must fail")
	}
	if _, err := buildJobs(config.Options{Graphite: true, Import: true}); err == nil {
		t.Fatal("--import without --days must fail")
	}
}
