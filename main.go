// Command fake-data-gen writes fake data to Grafana datasources.
//
// With no arguments it behaves like the old start.sh: it reads FD_DATASOURCE, FD_PORT, FD_SERVER, FD_GRAPHITE_VERSION
// (and FD_NR_API_KEY / FD_NR_ACCOUNT_ID for newrelic) from the environment. With arguments it accepts the same flags as the
// Node implementation.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/grafana/fake-data-gen/data"
	"github.com/grafana/fake-data-gen/internal/clock"
	"github.com/grafana/fake-data-gen/internal/config"
	"github.com/grafana/fake-data-gen/internal/dataset"
	"github.com/grafana/fake-data-gen/internal/elastic"
	"github.com/grafana/fake-data-gen/internal/grafanalive"
	"github.com/grafana/fake-data-gen/internal/graphite"
	"github.com/grafana/fake-data-gen/internal/influx"
	"github.com/grafana/fake-data-gen/internal/influx08"
	"github.com/grafana/fake-data-gen/internal/netdefault"
	"github.com/grafana/fake-data-gen/internal/newrelic"
	"github.com/grafana/fake-data-gen/internal/opentsdb"
	"github.com/grafana/fake-data-gen/internal/prom"
	"github.com/grafana/fake-data-gen/internal/sqlfeed"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

type job struct {
	name string
	run  func(ctx context.Context) error
}

func main() {
	log.SetFlags(log.LstdFlags)
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "fake-data-gen:", err)
		os.Exit(1)
	}
}

func newRng() *rand.Rand { return rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())) }

func run(args []string) error {
	if len(args) == 0 {
		var err error
		args, err = config.ArgsFromEnv(os.Getenv, netdefault.Gateway)
		if err != nil {
			return err
		}
		log.Printf("no arguments given, using environment: %s", strings.Join(config.RedactArgs(args), " "))
	}
	opts, err := config.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		config.Usage(os.Stdout)
		return nil
	}
	if err != nil {
		return err
	}
	if opts.ShowVersion {
		fmt.Println(version)
		return nil
	}
	if opts.Server == "" {
		opts.Server = "localhost"
	}

	jobs, err := buildJobs(opts)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		log.Println("nothing to do: select a datasource, e.g. --graphite --live")
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	errc := make(chan error, len(jobs))
	for _, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			log.Printf("starting %s", j.name)
			if err := j.run(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errc <- fmt.Errorf("%s: %w", j.name, err)
				stop()
			}
		}()
	}
	wg.Wait()
	close(errc)
	return errors.Join(drain(errc)...)
}

func drain(c <-chan error) []error {
	var errs []error
	for e := range c {
		errs = append(errs, e)
	}
	return errs
}

func portOr(p, def string) string {
	if p == "" {
		return def
	}
	return p
}

func buildJobs(o config.Options) ([]job, error) {
	if o.KairosDB {
		// The Node version declared --kairosdb but never implemented it (it threw a ReferenceError), so nobody can depend on it.
		return nil, errors.New("--kairosdb is not supported (it never worked in the Node version either)")
	}

	var jobs []job
	if o.Graphite && (o.Import || o.Live) {
		days := 0.0
		if o.Import {
			var err error
			if days, err = o.DaysValue(); err != nil {
				return nil, err
			}
		}
		jobs = append(jobs, job{"graphite", func(ctx context.Context) error { return runGraphite(ctx, o, days) }})
	}
	if o.OpenTSDB {
		jobs = append(jobs, job{"opentsdb", func(ctx context.Context) error {
			return opentsdb.NewFeed(opentsdb.Config{BaseURL: "http://" + o.Server + ":4242", Rng: newRng()}).Run(ctx)
		}})
	}
	if o.Prom {
		jobs = append(jobs, job{"prometheus", func(ctx context.Context) error {
			return prom.NewFeed(newRng()).Serve(ctx, ":9091")
		}})
	}
	if o.GrafanaLive {
		jobs = append(jobs, job{"grafanaLive", func(ctx context.Context) error {
			return grafanalive.Run(ctx, grafanalive.Config{BaseURL: "http://localhost"})
		}})
	}
	if o.InfluxDB08 {
		jobs = append(jobs, job{"influxdb08", func(ctx context.Context) error {
			return influx08.NewFeed(influx08.Config{Rng: newRng()}).Run(ctx)
		}})
	}
	if o.NewRelic {
		feed, err := newrelic.NewFeed(newrelic.Config{AccountID: o.AccountID, APIKey: o.APIKey, Rng: newRng(), Verbose: os.Getenv("FD_VERBOSE") != ""})
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job{"newrelic", feed.Run})
	}
	if o.InfluxDB {
		jobs = append(jobs, job{"influxdb", func(ctx context.Context) error {
			base := "http://" + o.Server + ":" + portOr(o.Port, "8086")
			log.Printf("connecting to %s : %s", o.Server, portOr(o.Port, "8086"))
			return influx.NewFeed(influx.Config{BaseURL: base, Rng: newRng()}).Run(ctx)
		}})
	}
	// credentials are the fixed ones the docker blocks create
	for _, db := range []struct {
		on    bool
		d     sqlfeed.Dialect
		creds sqlfeed.Creds
	}{
		{o.MySQL, sqlfeed.MySQL, sqlfeed.Creds{DB: "grafana", User: "grafana", Pwd: "password"}},
		{o.Postgres, sqlfeed.Postgres, sqlfeed.Creds{DB: "grafana", User: "grafana", Pwd: "password"}},
		{o.MSSQL, sqlfeed.MSSQL, sqlfeed.Creds{DB: "grafana", User: "grafana", Pwd: "Password!"}},
		{o.Vertica, sqlfeed.Vertica, sqlfeed.Creds{DB: "docker", User: "dbadmin", Pwd: "dbadmin"}},
	} {
		if !db.on {
			continue
		}
		jobs = append(jobs, job{db.d.Name, func(ctx context.Context) error {
			log.Printf("connecting to %s : %s", o.Server, portOr(o.Port, db.d.DefaultPort))
			conn, err := sqlfeed.Open(db.d, db.creds, o.Server, o.Port)
			if err != nil {
				return err
			}
			defer conn.Close()
			return sqlfeed.NewFeed(conn, db.d, newRng()).Run(ctx)
		}})
	}
	for _, es := range []struct {
		on bool
		v  elastic.Version
	}{{o.Elasticsearch, elastic.V2}, {o.Elasticsearch6, elastic.V6}, {o.Elasticsearch7, elastic.V7}} {
		if !es.on {
			continue
		}
		jobs = append(jobs, job{fmt.Sprintf("elasticsearch%d", es.v), func(ctx context.Context) error {
			base := "http://" + o.Server + ":" + portOr(o.Port, "9200")
			return elastic.NewFeed(elastic.Config{BaseURL: base, Version: es.v, Rng: newRng()}).Run(ctx)
		}})
	}
	return jobs, nil
}

func runGraphite(ctx context.Context, o config.Options, days float64) error {
	files, err := dataset.Load(data.FS, ".")
	if err != nil {
		return err
	}
	sink := graphite.NewSink(ctx, o.Server+":"+portOr(o.Port, "2003"))
	defer sink.Close()
	if err := sink.WaitReady(); err != nil {
		return err
	}

	if o.Import {
		log.Printf("importing %v days of data", days)
		if err := graphite.Import(ctx, sink.EmitWait, files, o.GraphiteVersion, days, clock.Real{}); err != nil {
			return err
		}
		sink.Flush()
		log.Println("Importing done")
	}
	if !o.Live {
		return nil
	}
	log.Println("Feeding live data")
	graphite.NewLive(files, o.GraphiteVersion, clock.Real{}, newRng(), sink.Emit).Run(ctx, sink.Flush)
	return nil
}
