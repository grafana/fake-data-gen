// Package config parses the command line and the FD_* environment, replacing commander and start.sh.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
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

// newFlagSet registers every flag on o and returns the set with one help line per flag.
func newFlagSet(o *Options) (*flag.FlagSet, []string) {
	fs := flag.NewFlagSet("fake-data-gen", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // errors are returned, and Usage prints the help

	var help []string
	describe := func(long, short, value, usage string) {
		name := "    --" + long + value
		if short != "" {
			name = "-" + short + ", --" + long + value
		}
		help = append(help, fmt.Sprintf("  %-32s %s", name, usage))
	}
	b := func(p *bool, long, short, usage string) {
		fs.BoolVar(p, long, false, usage)
		if short != "" {
			fs.BoolVar(p, short, false, usage)
		}
		describe(long, short, "", usage)
	}
	s := func(p *string, long, short, usage string) {
		fs.StringVar(p, long, "", usage)
		if short != "" {
			fs.StringVar(p, short, "", usage)
		}
		describe(long, short, " <value>", usage)
	}
	b(&o.Graphite, "graphite", "g", "feed graphite (needs --live and/or --import)")
	s(&o.GraphiteVersion, "graphite-version", "", "graphite version; 1.1 writes tagged series")
	b(&o.Import, "import", "i", "import history (graphite only, needs --days)")
	b(&o.Live, "live", "l", "feed live data (graphite only)")
	s(&o.Server, "server", "s", "host to write to (default localhost)")
	s(&o.Port, "port", "p", "port to write to (default depends on the datasource)")
	s(&o.Days, "days", "d", "number of days to import")
	b(&o.OpenTSDB, "opentsdb", "o", "feed OpenTSDB (always port 4242)")
	b(&o.InfluxDB, "influxdb", "", "feed InfluxDB")
	b(&o.InfluxDB08, "influxdb08", "", "feed InfluxDB 0.8")
	b(&o.KairosDB, "kairosdb", "", "not supported, exits with an error")
	b(&o.Elasticsearch, "elasticsearch", "", "feed Elasticsearch 2")
	b(&o.Elasticsearch6, "elasticsearch6", "", "feed Elasticsearch 6")
	b(&o.Elasticsearch7, "elasticsearch7", "", "feed Elasticsearch 7")
	b(&o.Prom, "prom", "", "serve Prometheus metrics on :9091")
	b(&o.MySQL, "mysql", "", "feed MySQL")
	b(&o.Postgres, "postgres", "", "feed PostgreSQL")
	b(&o.MSSQL, "mssql", "", "feed Microsoft SQL Server")
	b(&o.Vertica, "vertica", "", "feed Vertica")
	b(&o.NewRelic, "newrelic", "", "feed New Relic Insights (needs --apiKey and --accountId)")
	b(&o.GrafanaLive, "grafanaLive", "", "feed Grafana Live on http://localhost")
	s(&o.APIKey, "apiKey", "", "New Relic Insights insert key")
	s(&o.AccountID, "accountId", "", "New Relic account id")
	b(&o.ShowVersion, "version", "V", "print the version")
	describe("help", "h", "", "print this help")
	return fs, help
}

// Usage writes the list of flags to w.
func Usage(w io.Writer) {
	_, help := newFlagSet(&Options{})
	fmt.Fprintf(w, "Usage: fake-data-gen [flags]\n\nWithout flags the FD_* environment variables are used, see README.md.\n\n%s\n", strings.Join(help, "\n"))
}

// Parse parses args (without the program name). It returns flag.ErrHelp for -h and --help.
func Parse(args []string) (Options, error) {
	var o Options
	fs, _ := newFlagSet(&o)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return o, err
		}
		return o, fmt.Errorf("%w (see --help)", err)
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

// ignoresServer lists the datasources that never use --server, so they also run on a network without a default route.
var ignoresServer = map[string]bool{"prom": true, "grafanaLive": true, "influxdb08": true, "newrelic": true}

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
	ds := def("FD_DATASOURCE", "graphite")
	server := getenv("FD_SERVER")
	if server == "" {
		gw, err := gateway()
		switch {
		case err == nil:
			server = gw
		case ignoresServer[ds]:
			server = "localhost"
		default:
			return nil, fmt.Errorf("FD_SERVER not set and the default gateway is unknown: %w", err)
		}
	}
	args := []string{"--" + ds, "--server", server, "--port", def("FD_PORT", "2003"),
		"--live", "--import", "--days", "3", "--graphite-version", def("FD_GRAPHITE_VERSION", "0.9")}
	if ds == "newrelic" {
		args = append(args, "--apiKey", getenv("FD_NR_API_KEY"), "--accountId", getenv("FD_NR_ACCOUNT_ID"))
	}
	return args, nil
}

// RedactArgs returns a copy of args that is safe to log: the --apiKey value is replaced.
func RedactArgs(args []string) []string {
	out := append([]string(nil), args...)
	for i := 1; i < len(out); i++ {
		if out[i-1] == "--apiKey" && out[i] != "" {
			out[i] = "<redacted>"
		}
	}
	return out
}
