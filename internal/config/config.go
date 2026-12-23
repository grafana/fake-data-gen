// Package config parses the command line and the FD_* environment, replacing commander and start.sh.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
)

// Options are the parsed flags. Flag names match the Node app exactly.
type Options struct {
	Graphite        bool
	GraphiteVersion string
	Import          bool
	Live            bool
	Server          string
	Port            string
	Days            string

	OpenTSDB       bool
	InfluxDB       bool
	InfluxDB08     bool
	KairosDB       bool
	Elasticsearch  bool
	Elasticsearch6 bool
	Elasticsearch7 bool
	Prom           bool
	MySQL          bool
	Postgres       bool
	MSSQL          bool
	Vertica        bool
	NewRelic       bool
	GrafanaLive    bool

	APIKey    string
	AccountID string

	ShowVersion bool
}

// Parse parses args (without the program name).
func Parse(args []string) (Options, error) {
	var o Options
	fs := flag.NewFlagSet("fake-data-gen", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	b := func(p *bool, long, short string) {
		fs.BoolVar(p, long, false, "")
		if short != "" {
			fs.BoolVar(p, short, false, "")
		}
	}
	s := func(p *string, long, short string) {
		fs.StringVar(p, long, "", "")
		if short != "" {
			fs.StringVar(p, short, "", "")
		}
	}
	b(&o.Graphite, "graphite", "g")
	s(&o.GraphiteVersion, "graphite-version", "")
	b(&o.Import, "import", "i")
	b(&o.Live, "live", "l")
	s(&o.Server, "server", "s")
	s(&o.Port, "port", "p")
	s(&o.Days, "days", "d")
	b(&o.OpenTSDB, "opentsdb", "o")
	b(&o.InfluxDB, "influxdb", "")
	b(&o.InfluxDB08, "influxdb08", "")
	b(&o.KairosDB, "kairosdb", "")
	b(&o.Elasticsearch, "elasticsearch", "")
	b(&o.Elasticsearch6, "elasticsearch6", "")
	b(&o.Elasticsearch7, "elasticsearch7", "")
	b(&o.Prom, "prom", "")
	b(&o.MySQL, "mysql", "")
	b(&o.Postgres, "postgres", "")
	b(&o.MSSQL, "mssql", "")
	b(&o.Vertica, "vertica", "")
	b(&o.NewRelic, "newrelic", "")
	b(&o.GrafanaLive, "grafanaLive", "")
	s(&o.APIKey, "apiKey", "")
	s(&o.AccountID, "accountId", "")
	b(&o.ShowVersion, "version", "V")

	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.Import {
		if _, err := o.DaysValue(); err != nil {
			return o, err
		}
	}
	return o, nil
}

// DaysValue returns --days as a number. It is required for --import.
func (o Options) DaysValue() (float64, error) {
	if o.Days == "" {
		return 0, errors.New("need to specify number of days (--days)")
	}
	d, err := strconv.ParseFloat(o.Days, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid --days %q", o.Days)
	}
	return d, nil
}

// ArgsFromEnv builds the argument list start.sh used to build from FD_* variables:
//
//	--<FD_DATASOURCE> --server <FD_SERVER> --port <FD_PORT> --live --import --days 3 --graphite-version <FD_GRAPHITE_VERSION>
//
// plus --apiKey/--accountId for newrelic. gateway supplies the default server (the container's default route).
func ArgsFromEnv(getenv func(string) string, gateway func() (string, error)) ([]string, error) {
	def := func(k, d string) string {
		if v := getenv(k); v != "" {
			return v
		}
		return d
	}
	server := getenv("FD_SERVER")
	if server == "" {
		gw, err := gateway()
		if err != nil {
			return nil, fmt.Errorf("FD_SERVER not set and the default gateway is unknown: %w", err)
		}
		server = gw
	}
	ds := def("FD_DATASOURCE", "graphite")
	args := []string{"--" + ds, "--server", server, "--port", def("FD_PORT", "2003"),
		"--live", "--import", "--days", "3", "--graphite-version", def("FD_GRAPHITE_VERSION", "0.9")}
	if ds == "newrelic" {
		args = append(args, "--apiKey", getenv("FD_NR_API_KEY"), "--accountId", getenv("FD_NR_ACCOUNT_ID"))
	}
	return args, nil
}
